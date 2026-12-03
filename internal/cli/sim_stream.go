package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"blackburn/internal/nativedx"
	"blackburn/internal/xcodefree"
)

func (a *App) simStream(s *Session, args []string) error {
	var udid string
	dir := ""
	fps, width, quality := 24, 420, 75
	dry, asJSON := false, false
	f, err := pipelineParse("sim stream", args, func(f *flag.FlagSet) {
		f.StringVar(&dir, "dir", "", "project")
		f.StringVar(&udid, "udid", "", "simulator")
		f.IntVar(&fps, "fps", fps, "frames per second (1..30)")
		f.IntVar(&width, "max-width", width, "maximum width (160..1200)")
		f.IntVar(&quality, "quality", quality, "JPEG quality (30..95)")
		f.BoolVar(&dry, "dry-run", false, "plan only")
		f.BoolVar(&asJSON, "json", false, "JSON plan output")
	})
	if err != nil {
		return err
	}
	if f.NArg() != 0 || fps < 1 || fps > 30 || width < 160 || width > 1200 || quality < 30 || quality > 95 {
		return fail("INVALID_ARGUMENT", "invalid stream arguments", 2)
	}
	ep := s.Endpoint
	if ep.Provider == "direct-ios" {
		return fail("CAPABILITY_UNSUPPORTED", "stream requires a macOS endpoint", 3)
	}
	udid, err = a.pipelineUDIDFor(ep, udid, dir)
	if err != nil {
		if !dry {
			return err
		}
		udid = "booted"
	}
	options := fmt.Sprintf(" --udid %s --fps %d --max-width %d --quality %d", quote(udid), fps, width, quality)
	version := nativedx.AssetsVersion()
	assetsPath := ".blackburn/hotreload/" + version
	command := `exec "$HOME/` + assetsPath + `/blackburn-sim-stream"` + options
	if dry {
		return a.pipelineResult(map[string]any{"schema_version": 1, "dry_run": true, "udid": udid, "fps": fps, "max_width": width, "quality": quality, "command": command}, nil, asJSON)
	}
	releaseHolder := a.registerSimHolder(s, udid)
	defer releaseHolder()
	// A private directory prevents socket collisions and cross-user ControlMaster reuse.
	temp, err := os.MkdirTemp("", "blackburn-stream-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	control := filepath.Join(temp, "ssh.sock")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	remote := func(command string) (string, error) {
		argv := xcodefree.SSHArgs(ep, control, command)
		if len(argv) == 0 {
			return "", fail("INVALID_ARGUMENT", "invalid SSH endpoint", 2)
		}
		setup, cancel := context.WithTimeout(ctx, a.longTimeout())
		defer cancel()
		return a.Run(setup, argv, a.Env)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = a.Run(cleanup, []string{"ssh", "-o", "BatchMode=yes", "-S", control, "-O", "exit", "--", ep.SSH}, a.Env)
	}()
	assets := nativedx.EmbeddedAssets()
	names := make([]string, 0, len(assets))
	for name := range assets {
		names = append(names, name)
	}
	sort.Strings(names)
	remoteAssetPath := func(name string) string { return `"$HOME"/` + quote(assetsPath+"/"+name) }
	checks := []string{"test -f " + remoteAssetPath(".blackburn-assets-version"), "test \"$(cat " + remoteAssetPath(".blackburn-assets-version") + " 2>/dev/null)\" = " + quote(version)}
	for _, name := range names {
		checks = append(checks, "test -f "+remoteAssetPath(name))
	}
	probe := `printf '%s' "$HOME"; printf '\000'; if ` + strings.Join(checks, " && ") + `; then printf 'cached'; else printf 'sync'; fi`
	// Keep the cache probe in the HOME SSH round trip so a hit never sends asset payloads.
	home, err := remote(probe)
	if err != nil {
		return err
	}
	home, cacheStatus, hasCacheStatus := strings.Cut(home, "\x00")
	home = strings.TrimSpace(home)
	if !filepath.IsAbs(home) || strings.ContainsAny(home, "\r\n\x00") {
		return fmt.Errorf("invalid guest HOME")
	}
	assetsDir := filepath.ToSlash(filepath.Join(home, assetsPath))
	versionFile := assetsDir + "/.blackburn-assets-version"
	if !hasCacheStatus || strings.TrimSpace(cacheStatus) != "cached" {
		sync := "mkdir -p " + quote(assetsDir)
		for _, name := range names {
			tempFile := quote(assetsDir+"/."+name+".tmp.") + "$$"
			sync += " && printf '%s' " + quote(base64.StdEncoding.EncodeToString(assets[name])) + " | /usr/bin/base64 -D > " + tempFile + " && mv -f " + tempFile + " " + quote(assetsDir+"/"+name)
		}
		markerTemp := quote(versionFile+".tmp.") + "$$"
		sync += " && printf '%s' " + quote(version) + " > " + markerTemp + " && mv -f " + markerTemp + " " + quote(versionFile)
		if _, err = remote(sync); err != nil {
			return err
		}
	}
	// `ensure-streamer` checks the compiled binary against the guest Xcode toolchain on every start.
	binary := assetsDir + "/blackburn-sim-stream"
	out, err := remote("python3 " + quote(assetsDir+"/blackburn-hotreload.py") + " ensure-streamer --src-dir " + quote(assetsDir) + " --out " + quote(binary))
	if err != nil {
		return err
	}
	var result struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err = json.Unmarshal([]byte(out), &result); err != nil {
		return fmt.Errorf("invalid streamer response: %w", err)
	}
	if !result.OK {
		return fmt.Errorf("compile simulator streamer: %s", result.Error)
	}
	argv := xcodefree.SSHArgs(ep, control, "exec "+quote(binary)+options)
	if len(argv) == 0 {
		return fail("INVALID_ARGUMENT", "invalid SSH endpoint", 2)
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = a.Env, a.In, a.Out, a.Err
	return cmd.Run()
}
