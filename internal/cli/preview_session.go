package cli

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"blackburn/internal/config"
	"blackburn/internal/nativedx"
	"blackburn/internal/xcodefree"
)

type previewSession struct {
	app                               *App
	dir                               string
	ep                                config.Endpoint
	options                           xcodefree.BuildOptions
	controlPath                       string
	lastXcodegenHash                  string
	cachedAppPath, cachedBundleID     string
	simulatorBooted                   bool
	hotReloadEnabled, hotReloadReady  bool
	hotReloadSeq                      int
	guestHotReloadDir, guestAssetsDir string
	guestRuntimeDylib, guestBuildLog  string
	guestCompileIndex, guestWorkspace string
	prevSwiftContents                 map[string]string
	workspace                         string
	assetsReady, commandsRan          bool
}

func newPreviewSession(a *App, dir string, ep config.Endpoint, options xcodefree.BuildOptions, hot bool) (*previewSession, error) {
	summary, err := xcodefree.DetectProject(dir)
	if err != nil {
		return nil, err
	}
	root := dir
	for _, p := range []string{summary.ProjectYML, summary.Workspace, summary.Xcodeproj} {
		if p != "" {
			root = filepath.Dir(p)
			break
		}
	}
	if summary.SwiftPM != "" {
		root = summary.SwiftPM
	}
	ws, err := xcodefree.WorkspacePath(root)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(ep.SSH + "\x00" + ws))
	hash := hex.EncodeToString(sum[:8])
	return &previewSession{app: a, dir: root, ep: ep, options: options, hotReloadEnabled: hot,
		workspace: ws, controlPath: filepath.Join(os.TempDir(), "blackburn-ssh-"+hash+".sock"),
		guestHotReloadDir: "/private/tmp/blackburn-hr-" + hash}, nil
}
func (s *previewSession) remote(ctx context.Context, command string) (string, error) {
	s.commandsRan = true
	return s.app.Run(ctx, xcodefree.SSHArgs(s.ep, s.controlPath, command), s.app.Env)
}
func (s *previewSession) close() {
	if !s.commandsRan || s.options.DryRun {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = s.app.Run(ctx, []string{"ssh", "-o", "BatchMode=yes", "-S", s.controlPath, "-O", "exit", "--", s.ep.SSH}, s.app.Env)
}
func (s *previewSession) guestTool(ctx context.Context, args ...string) (nativedx.HotReloadResult, error) {
	command := "python3 " + quote(s.guestAssetsDir+"/blackburn-hotreload.py")
	for _, arg := range args {
		command += " " + quote(arg)
	}
	out, err := s.remote(ctx, command)
	var result nativedx.HotReloadResult
	if err != nil {
		return result, err
	}
	if err = json.Unmarshal([]byte(strings.TrimSpace(out)), &result); err != nil {
		return result, fmt.Errorf("invalid hot reload response: %w", err)
	}
	if !result.OK {
		return result, fmt.Errorf("hot reload: %s %s", result.FallbackReason, result.Error)
	}
	return result, nil
}
func (s *previewSession) prepareRuntime(ctx context.Context) error {
	if s.assetsReady {
		return nil
	}
	home, err := s.remote(ctx, `printf '%s' "$HOME"`)
	if err != nil {
		return err
	}
	home = strings.TrimSpace(home)
	if !filepath.IsAbs(home) || strings.ContainsAny(home, "\r\n\x00") {
		return fmt.Errorf("invalid guest HOME")
	}
	s.guestWorkspace = filepath.ToSlash(filepath.Join(home, s.workspace))
	s.guestAssetsDir = filepath.ToSlash(filepath.Join(home, ".blackburn/hotreload", nativedx.AssetsVersion()))
	s.guestRuntimeDylib = s.guestAssetsDir + "/libBlackburnHotReload.dylib"
	s.guestBuildLog = s.guestHotReloadDir + "/build.log"
	s.guestCompileIndex = s.guestHotReloadDir + "/compile_index.json"
	assets := nativedx.EmbeddedAssets()
	keys := make([]string, 0, len(assets))
	for k := range assets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	command := "mkdir -p " + quote(s.guestAssetsDir) + " " + quote(s.guestHotReloadDir)
	for _, name := range keys {
		command += " && printf '%s' " + quote(base64.StdEncoding.EncodeToString(assets[name])) + " | /usr/bin/base64 -D > " + quote(s.guestAssetsDir+"/"+name)
	}
	if _, err = s.remote(ctx, command); err != nil {
		return err
	}
	arch := s.ep.Architecture
	if arch == "" {
		arch = "x86_64"
	}
	_, err = s.guestTool(ctx, "ensure-runtime", "--src-dir", s.guestAssetsDir, "--arch", arch, "--out", s.guestRuntimeDylib)
	if err == nil {
		s.assetsReady = true
	}
	return err
}
func (s *previewSession) swiftContents(snap map[string]nativedx.FileStamp) (map[string]string, error) {
	files := map[string]string{}
	for file := range snap {
		if filepath.Ext(file) != ".swift" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.dir, filepath.FromSlash(file)))
		if err != nil {
			return nil, err
		}
		files[file] = string(b)
	}
	return files, nil
}
func (s *previewSession) runRebuild(ctx context.Context, changed []string, fallback string) (detail nativedx.PreviewBuildResult) {
	start := time.Now()
	detail.Mode, detail.FallbackReason = "rebuild", fallback
	defer func() { detail.DurationMs = time.Since(start).Milliseconds() }()
	snap, err := nativedx.SnapshotTree(s.dir)
	if err != nil {
		detail.Err = err
		return
	}
	contents, err := s.swiftContents(snap)
	if err != nil {
		detail.Err = err
		return
	}
	hash, err := nativedx.XcodegenFingerprint(s.dir, snap)
	if err != nil {
		detail.Err = err
		return
	}
	o := s.options
	o.ControlPath = s.controlPath
	o.SkipXcodegen = s.lastXcodegenHash != "" && s.lastXcodegenHash == hash
	if s.lastXcodegenHash == hash {
		o.CachedAppPath, o.CachedBundleID = s.cachedAppPath, s.cachedBundleID
	}
	o.SkipBootStatus = s.simulatorBooted
	s.hotReloadReady = false
	prepared := false
	if s.hotReloadEnabled && !o.DryRun {
		if err = s.prepareRuntime(ctx); err == nil {
			prepared = true
			o.ExtraBuildArgs = []string{"ENABLE_DEBUG_DYLIB=NO", "EMIT_FRONTEND_COMMAND_LINES=YES", "SWIFT_ENABLE_OPAQUE_TYPE_ERASURE=YES", "OTHER_LDFLAGS=$(inherited) -Xlinker -interposable"}
			o.BuildLogPath = s.guestBuildLog
			o.LaunchEnv = map[string]string{"SIMCTL_CHILD_DYLD_INSERT_LIBRARIES": s.guestRuntimeDylib, "SIMCTL_CHILD_BLACKBURN_HOTRELOAD_DIR": s.guestHotReloadDir}
			clear := "rm -f " + quote(s.guestHotReloadDir+"/trigger.json") + " " + quote(s.guestHotReloadDir+"/ack.json")
			if s.lastXcodegenHash != hash {
				clear += " " + quote(s.guestCompileIndex)
			}
			_, err = s.remote(ctx, clear)
			if err != nil {
				detail.Err = err
				return
			}
		} else {
			detail.FallbackReason = "runtime_unavailable"
			detail.Message = "Rebuild (hot reload runtime unavailable: " + err.Error() + ")"
		}
	}
	s.commandsRan = !o.DryRun || s.commandsRan
	result, err := s.app.nativeClient().Build(ctx, s.dir, s.ep, o)
	if err != nil && (o.SkipXcodegen || o.SkipBootStatus || o.CachedAppPath != "") {
		s.lastXcodegenHash, s.cachedAppPath, s.cachedBundleID = "", "", ""
		s.simulatorBooted = false
		o.SkipXcodegen, o.SkipBootStatus = false, false
		o.CachedAppPath, o.CachedBundleID = "", ""
		result, err = s.app.nativeClient().Build(ctx, s.dir, s.ep, o)
	}
	if err != nil {
		detail.Err = err
		return
	}
	s.cachedAppPath, s.cachedBundleID = result.AppPath, result.BundleID
	s.lastXcodegenHash = hash
	s.simulatorBooted = o.UDID != ""
	s.prevSwiftContents = contents
	if prepared {
		// A full rebuild restarts the app; sequence numbers stay monotonic for this session.
		index, indexErr := s.guestTool(ctx, "extract-index", "--log", s.guestBuildLog, "--workspace", s.guestWorkspace, "--out", s.guestCompileIndex)
		s.hotReloadReady = indexErr == nil && index.FilesIndexed > 0
		if !s.hotReloadReady {
			detail.FallbackReason = "compile_index_unavailable"
		}
	}
	if detail.Message == "" {
		detail.Message = "Build completed"
	}
	return
}
func (s *previewSession) build(ctx context.Context, changed []string) nativedx.PreviewBuildResult {
	if !s.hotReloadEnabled || !s.hotReloadReady {
		return s.runRebuild(ctx, changed, "")
	}
	snap, err := nativedx.SnapshotTree(s.dir)
	if err != nil {
		return nativedx.PreviewBuildResult{Err: err}
	}
	curr, err := s.swiftContents(snap)
	if err != nil {
		return nativedx.PreviewBuildResult{Err: err}
	}
	eligible, reason := nativedx.ClassifyHotReload(changed, s.prevSwiftContents, curr)
	if !eligible {
		return s.runRebuild(ctx, changed, reason)
	}
	return s.runHotReload(ctx, changed, curr)
}
func (s *previewSession) runHotReload(ctx context.Context, changed []string, curr map[string]string) (detail nativedx.PreviewBuildResult) {
	start := time.Now()
	defer func() { detail.DurationMs = time.Since(start).Milliseconds() }()
	if err := s.app.nativeClient().SyncFiles(ctx, s.dir, s.ep, s.controlPath, changed); err != nil {
		return s.runRebuild(ctx, changed, "targeted_sync_failed")
	}
	detail.Mode = "hot-reload"
	for _, file := range changed {
		s.hotReloadSeq++
		result, err := s.guestTool(ctx, "recompile", "--index", s.guestCompileIndex, "--file", file, "--seq", fmt.Sprint(s.hotReloadSeq), "--out-dir", s.guestHotReloadDir)
		if result.CompileError {
			detail.Err = fmt.Errorf("Swift compilation failed: %s", result.Error)
			return
		}
		if err != nil {
			reason := result.FallbackReason
			if reason == "" {
				reason = "hot_reload_failed"
			}
			return s.runRebuild(ctx, changed, reason)
		}
		detail.ReboundSymbols += result.ReboundSymbols
	}
	s.prevSwiftContents = curr
	detail.Message = "Hot reload completed"
	return
}
