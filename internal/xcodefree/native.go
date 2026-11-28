package xcodefree

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"blackburn/internal/config"
)

type Runner func(ctx context.Context, args, env []string) (string, error)
type Client struct {
	Run Runner
	Env []string
}
type GenerateResult struct {
	Workspace, Project, Output string
	Commands                   [][]string
}
type BuildOptions struct {
	Target, Configuration, Scheme, UDID, DerivedData string
	DryRun                                           bool
	ControlPath                                      string
	SkipXcodegen, SkipBootStatus                     bool
	CachedAppPath, CachedBundleID                    string
	ExtraBuildArgs                                   []string
	LaunchEnv                                        map[string]string
	BuildLogPath                                     string
}
type BuildResult struct {
	Workspace, AppPath, BundleID, Output string
	Commands                             [][]string
	DryRun                               bool
}
type TestOptions struct {
	Scheme, UDID string
	DryRun       bool
}
type TestResult struct {
	Workspace, Output string
	Commands          [][]string
	DryRun            bool
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func shellArgs(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = quote(a)
	}
	return strings.Join(q, " ")
}
func ssh(ep config.Endpoint, command string) []string {
	return []string{"ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "--", ep.SSH, command}
}

// SSHArgs returns nil for unsafe endpoints or control paths.
func SSHArgs(ep config.Endpoint, controlPath, command string) []string {
	if validateEndpoint(ep) != nil || strings.ContainsAny(controlPath, "\x00\r\n") {
		return nil
	}
	return sshWithControl(ep, controlPath, command)
}
func sshWithControl(ep config.Endpoint, controlPath, command string) []string {
	if controlPath == "" {
		return ssh(ep, command)
	}
	return []string{"ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "ControlMaster=auto", "-o", "ControlPath=" + controlPath, "-o", "ControlPersist=600", "--", ep.SSH, command}
}
func WorkspacePath(dir string) (string, error) {
	s, err := DetectProject(dir)
	if err != nil {
		return "", err
	}
	return workspace(summaryRoot(s))
}
func rsyncControl(controlPath string) []string {
	if controlPath == "" {
		return nil
	}
	return []string{"-e", "ssh -o BatchMode=yes -o ConnectTimeout=5 -o ControlMaster=auto -o ControlPath=" + quote(controlPath) + " -o ControlPersist=600"}
}
func validateEndpoint(ep config.Endpoint) error {
	if !regexp.MustCompile(`^[A-Za-z0-9_@][A-Za-z0-9_.@-]*$`).MatchString(ep.SSH) {
		return fmt.Errorf("invalid SSH endpoint")
	}
	return nil
}
func workspace(dir string) (string, error) {
	root := dir
	if !isSwiftPM(root) {
		root = projectRoot(root)
	}
	abs, e := filepath.Abs(root)
	if e != nil {
		return "", e
	}
	sum := sha256.Sum256([]byte(abs))
	ws := ".blackburn/workspaces/" + hex.EncodeToString(sum[:8])
	if isSwiftPM(abs) {
		ws += "/" + filepath.Base(abs)
	}
	return ws, nil
}
func inWorkspace(ws string, args ...string) string {
	return "cd \"$HOME\"/" + quote(ws) + " && " + shellArgs(args)
}
func (c Client) call(ctx context.Context, args []string) (string, error) {
	if c.Run != nil {
		return c.Run(ctx, args, c.Env)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = append(os.Environ(), c.Env...)
	b, e := cmd.CombinedOutput()
	if e != nil {
		return string(b), fmt.Errorf("%s: %w: %s", args[0], e, strings.TrimSpace(string(b)))
	}
	return string(b), nil
}
func syncCommands(dir, ws string, ep config.Endpoint) [][]string {
	return syncCommandsWithOpts(dir, ws, ep, "", false)
}
func syncCommandsWithOpts(dir, ws string, ep config.Endpoint, controlPath string, protectGeneratedXcodeproj bool) [][]string {
	root := dir
	if !isSwiftPM(root) {
		root = projectRoot(root)
	}
	abs, _ := filepath.Abs(root)
	args := []string{"rsync", "-az", "--delete", "--exclude=.git", "--exclude=DerivedData", "--exclude=.blackburn-hotreload"}
	if protectGeneratedXcodeproj {
		args = append(args, "--exclude=*.xcodeproj")
	}
	args = append(args, rsyncControl(controlPath)...)
	args = append(args, "--", abs+string(filepath.Separator), ep.SSH+":"+ws+"/")
	return [][]string{sshWithControl(ep, controlPath, "mkdir -p \"$HOME\"/"+quote(ws)), args}
}
func (c Client) SyncFiles(ctx context.Context, dir string, ep config.Endpoint, controlPath string, relFiles []string) error {
	if SSHArgs(ep, controlPath, "") == nil {
		return fmt.Errorf("invalid SSH options")
	}
	if len(relFiles) == 0 {
		return fmt.Errorf("no files to sync")
	}
	s, err := DetectProject(dir)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(summaryRoot(s))
	if err != nil {
		return err
	}
	ws, err := workspace(root)
	if err != nil {
		return err
	}
	args := append([]string{"rsync", "-az", "--relative"}, rsyncControl(controlPath)...)
	args = append(args, "--")
	for _, rel := range relFiles {
		if rel == "" || filepath.IsAbs(rel) || filepath.Clean(rel) != rel || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.ContainsAny(rel, "\x00\r\n") {
			return fmt.Errorf("unsafe relative path %q", rel)
		}
		full, e := filepath.EvalSymlinks(filepath.Join(root, rel))
		if e != nil {
			return e
		}
		inside, e := filepath.Rel(root, full)
		if e != nil || inside == ".." || strings.HasPrefix(inside, "../") {
			return fmt.Errorf("path escapes project: %q", rel)
		}
		info, e := os.Stat(full)
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("not a regular file: %q", rel)
		}
		args = append(args, root+"/./"+filepath.ToSlash(rel))
	}
	args = append(args, ep.SSH+":"+ws+"/")
	_, err = c.call(ctx, args)
	return err
}
func (c Client) execute(ctx context.Context, commands [][]string, dry bool) (string, error) {
	if dry {
		return "", nil
	}
	out := ""
	for _, args := range commands {
		s, e := c.call(ctx, args)
		out += s
		if e != nil {
			return out, e
		}
	}
	return out, nil
}
func (c Client) GenerateXcodeproj(ctx context.Context, dir string, ep config.Endpoint, syncBack bool) (GenerateResult, error) {
	r := GenerateResult{}
	if e := validateEndpoint(ep); e != nil {
		return r, e
	}
	s, e := DetectProject(dir)
	if e != nil {
		return r, e
	}
	if s.ProjectYML == "" {
		return r, fmt.Errorf("project.yml is required")
	}
	root := summaryRoot(s)
	ws, e := workspace(root)
	if e != nil {
		return r, e
	}
	r.Workspace = ws
	r.Project = filepath.Join(root, s.Name+".xcodeproj")
	r.Commands = syncCommands(root, ws, ep)
	r.Commands = append(r.Commands, ssh(ep, inWorkspace(ws, "xcodegen", "generate")))
	r.Output, e = c.execute(ctx, r.Commands, false)
	if e != nil {
		return r, e
	}
	check := ssh(ep, inWorkspace(ws, "xcodebuild", "-project", s.Name+".xcodeproj", "-list", "-json"))
	r.Commands = append(r.Commands, check)
	out, e := c.call(ctx, check)
	r.Output += out
	if e != nil {
		return r, e
	}
	var listed map[string]json.RawMessage
	if e = decodeJSONPayload(out, '{', &listed); e != nil {
		return r, fmt.Errorf("invalid xcodebuild project listing: %w", e)
	}
	if len(listed["project"]) == 0 && len(listed["workspace"]) == 0 {
		return r, fmt.Errorf("xcodebuild listing contains no project")
	}
	if syncBack {
		cmd := []string{"rsync", "-az", "--", ep.SSH + ":" + ws + "/" + s.Name + ".xcodeproj", root + string(filepath.Separator)}
		r.Commands = append(r.Commands, cmd)
		out, e = c.call(ctx, cmd)
		r.Output += out
	}
	return r, e
}
func projectArgs(s ProjectSummary) []string {
	if s.Workspace != "" {
		return []string{"-workspace", filepath.Base(s.Workspace)}
	}
	if s.SwiftPM != "" && s.Xcodeproj == "" {
		return nil
	}
	name := s.Name + ".xcodeproj"
	if s.Xcodeproj != "" {
		name = filepath.Base(s.Xcodeproj)
	}
	return []string{"-project", name}
}
func decodeJSONPayload(out string, open byte, dst any) error {
	trimmed := strings.TrimSpace(out)
	if err := json.Unmarshal([]byte(trimmed), dst); err == nil {
		return nil
	}
	for i := 0; i < len(out); i++ {
		if out[i] == open && (i == 0 || out[i-1] == '\n' || out[i-1] == '\r') {
			dec := json.NewDecoder(strings.NewReader(out[i:]))
			if err := dec.Decode(dst); err == nil {
				return nil
			}
		}
	}
	return json.Unmarshal([]byte(trimmed), dst)
}
func decodeSettings(out string) (map[string]string, error) {
	var list []struct {
		BuildSettings map[string]any `json:"buildSettings"`
	}
	if e := decodeJSONPayload(out, '[', &list); e != nil {
		return nil, e
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("no build settings returned")
	}
	selected := list[0].BuildSettings
	for _, entry := range list {
		b := entry.BuildSettings
		if b["WRAPPER_EXTENSION"] == "app" || b["PRODUCT_TYPE"] == "com.apple.product-type.application" || strings.HasSuffix(fmt.Sprint(b["WRAPPER_NAME"]), ".app") {
			selected = b
			break
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("no build settings returned")
	}
	settings := map[string]string{}
	for k, v := range selected {
		settings[k] = fmt.Sprint(v)
	}
	return settings, nil
}
func (c Client) EffectiveBuildSettings(ctx context.Context, dir string, ep config.Endpoint, scheme, configuration, sdk string) (map[string]string, error) {
	if e := validateEndpoint(ep); e != nil {
		return nil, e
	}
	s, e := DetectProject(dir)
	if e != nil {
		return nil, e
	}
	root := summaryRoot(s)
	ws, e := workspace(root)
	if e != nil {
		return nil, e
	}
	if scheme == "" {
		scheme = s.Name
	}
	if configuration == "" {
		configuration = "Debug"
	}
	if sdk == "" {
		sdk = "iphonesimulator"
	}
	cmd := append([]string{"xcodebuild"}, projectArgs(s)...)
	cmd = append(cmd, "-scheme", scheme, "-configuration", configuration, "-sdk", sdk, "-showBuildSettings", "-json")
	out, e := c.call(ctx, ssh(ep, inWorkspace(ws, cmd...)))
	if e != nil {
		return nil, e
	}
	return decodeSettings(out)
}
func prepareCommands(dir, ws string, s ProjectSummary, ep config.Endpoint) [][]string {
	cmds := syncCommands(summaryRoot(s), ws, ep)
	if s.ProjectYML != "" {
		cmds = append(cmds, ssh(ep, inWorkspace(ws, "xcodegen", "generate")))
	}
	return cmds
}
func (c Client) Build(ctx context.Context, dir string, ep config.Endpoint, o BuildOptions) (BuildResult, error) {
	r := BuildResult{DryRun: o.DryRun}
	if SSHArgs(ep, o.ControlPath, "") == nil || strings.ContainsAny(o.BuildLogPath, "\r\n\x00") {
		return r, fmt.Errorf("invalid SSH options or build log path")
	}
	for _, arg := range o.ExtraBuildArgs {
		if strings.TrimSpace(arg) == "" || strings.ContainsAny(arg, "\r\n\x00") {
			return r, fmt.Errorf("invalid extra build argument")
		}
	}
	keys := make([]string, 0, len(o.LaunchEnv))
	for k, v := range o.LaunchEnv {
		if !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(k) || strings.ContainsRune(v, '\x00') {
			return r, fmt.Errorf("invalid launch environment")
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	remote := func(command string) []string { return sshWithControl(ep, o.ControlPath, command) }
	if e := validateEndpoint(ep); e != nil {
		return r, e
	}
	if o.Target == "" {
		o.Target = "simulator"
	}
	if o.Target != "simulator" && o.Target != "device" {
		return r, fmt.Errorf("target must be simulator or device")
	}
	s, e := DetectProject(dir)
	if e != nil {
		return r, e
	}
	root := summaryRoot(s)
	ws, e := workspace(root)
	if e != nil {
		return r, e
	}
	r.Workspace = ws
	if o.Configuration == "" {
		o.Configuration = "Debug"
	}
	if o.Scheme == "" {
		o.Scheme = s.Name
	}
	if o.DerivedData == "" {
		if s.SwiftPM != "" && s.Xcodeproj == "" {
			o.DerivedData = "../DerivedData"
		} else {
			o.DerivedData = "DerivedData"
		}
	}
	sdk := "iphonesimulator"
	dest := "generic/platform=iOS Simulator"
	if o.Target == "device" {
		sdk = "iphoneos"
		dest = "generic/platform=iOS"
	} else if o.UDID != "" {
		dest = "id=" + o.UDID
	}
	args := append([]string{"xcodebuild"}, projectArgs(s)...)
	args = append(args, "build", "-scheme", o.Scheme, "-configuration", o.Configuration, "-sdk", sdk, "-destination", dest, "-derivedDataPath", o.DerivedData)
	if o.Target == "simulator" {
		args = append(args, "ONLY_ACTIVE_ARCH=YES")
	}
	args = append(args, o.ExtraBuildArgs...)
	r.Commands = syncCommandsWithOpts(root, ws, ep, o.ControlPath, s.ProjectYML != "" && s.Xcodeproj == "")
	if s.ProjectYML != "" && !o.SkipXcodegen {
		r.Commands = append(r.Commands, remote(inWorkspace(ws, "xcodegen", "generate")))
	}
	command := inWorkspace(ws, args...)
	if o.BuildLogPath != "" {
		script := "set -o pipefail; mkdir -p \"$(dirname " + quote(o.BuildLogPath) + ")\" && " + shellArgs(args) + " 2>&1 | tee " + quote(o.BuildLogPath)
		command = inWorkspace(ws, "bash", "-c", script)
	}
	r.Commands = append(r.Commands, remote(command))
	r.Output, e = c.execute(ctx, r.Commands, o.DryRun)
	if e != nil {
		return r, e
	}
	if o.Target == "simulator" && o.UDID != "" {
		if o.CachedAppPath != "" && o.CachedBundleID != "" {
			r.AppPath, r.BundleID = o.CachedAppPath, o.CachedBundleID
		} else {
			settingsArgs := append([]string{"xcodebuild"}, projectArgs(s)...)
			settingsArgs = append(settingsArgs, "-scheme", o.Scheme, "-configuration", o.Configuration, "-sdk", sdk, "-destination", dest, "-derivedDataPath", o.DerivedData, "-showBuildSettings", "-json")
			settingsCmd := remote(inWorkspace(ws, settingsArgs...))
			r.Commands = append(r.Commands, settingsCmd)
			r.AppPath = filepath.ToSlash(filepath.Join(o.DerivedData, "Build", "Products", o.Configuration+"-"+sdk, s.Name+".app"))
			r.BundleID = s.BundleID
			if !o.DryRun {
				out, e := c.call(ctx, settingsCmd)
				if e != nil {
					return r, e
				}
				settings, decodeErr := decodeSettings(out)
				if decodeErr == nil && settings["TARGET_BUILD_DIR"] != "" && settings["WRAPPER_NAME"] != "" && settings["PRODUCT_BUNDLE_IDENTIFIER"] != "" {
					r.AppPath = filepath.ToSlash(filepath.Join(settings["TARGET_BUILD_DIR"], settings["WRAPPER_NAME"]))
					r.BundleID = settings["PRODUCT_BUNDLE_IDENTIFIER"]
				} else if s.SwiftPM != "" {
					productsDir := filepath.ToSlash(filepath.Join(o.DerivedData, "Build", "Products", o.Configuration+"-"+sdk))
					probe := remote(`cd "$HOME"/` + quote(ws) + ` && app=$(find ` + quote(productsDir) + ` -maxdepth 1 -name '*.app' -print | head -n 1); [ -n "$app" ] && id=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$app/Info.plist") && printf '%s\n%s\n' "$app" "$id"`)
					r.Commands = append(r.Commands, probe)
					probeOut, probeErr := c.call(ctx, probe)
					if probeErr != nil {
						return r, fmt.Errorf("locate built .swiftpm app: %w", probeErr)
					}
					lines := strings.Split(strings.TrimSpace(probeOut), "\n")
					if len(lines) < 2 || strings.TrimSpace(lines[0]) == "" || strings.TrimSpace(lines[1]) == "" {
						return r, fmt.Errorf("built .swiftpm app or bundle ID not found in %s", productsDir)
					}
					r.AppPath = strings.TrimSpace(lines[0])
					r.BundleID = strings.TrimSpace(lines[1])
				} else if decodeErr != nil {
					return r, decodeErr
				} else {
					return r, fmt.Errorf("build settings missing app path or bundle ID")
				}
			}
		}
		boot := remote(inWorkspace(ws, "xcrun", "simctl", "bootstatus", o.UDID, "-b"))
		install := remote(inWorkspace(ws, "xcrun", "simctl", "install", o.UDID, r.AppPath))
		launchArgs := []string{"xcrun", "simctl", "launch"}
		if len(keys) > 0 {
			launchArgs = append(launchArgs, "--terminate-running-process")
		}
		launchArgs = append(launchArgs, o.UDID, r.BundleID)
		launchCommand := inWorkspace(ws, launchArgs...)
		if len(keys) > 0 {
			assignments := make([]string, 0, len(keys))
			for _, k := range keys {
				assignments = append(assignments, k+"="+quote(o.LaunchEnv[k]))
			}
			launchCommand = "cd \"$HOME\"/" + quote(ws) + " && env " + strings.Join(assignments, " ") + " " + shellArgs(launchArgs)
		}
		launch := remote(launchCommand)
		commands := [][]string{}
		if !o.SkipBootStatus {
			commands = append(commands, boot)
		}
		commands = append(commands, install, launch)
		r.Commands = append(r.Commands, commands...)
		out, e := c.execute(ctx, commands, o.DryRun)
		r.Output += out
		if e != nil {
			return r, e
		}
	}
	return r, nil
}
func (c Client) Test(ctx context.Context, dir string, ep config.Endpoint, o TestOptions) (TestResult, error) {
	r := TestResult{DryRun: o.DryRun}
	if e := validateEndpoint(ep); e != nil {
		return r, e
	}
	if o.UDID == "" {
		return r, fmt.Errorf("simulator UDID is required")
	}
	s, e := DetectProject(dir)
	if e != nil {
		return r, e
	}
	root := summaryRoot(s)
	ws, e := workspace(root)
	if e != nil {
		return r, e
	}
	r.Workspace = ws
	if o.Scheme == "" {
		o.Scheme = s.Name
	}
	args := append([]string{"xcodebuild"}, projectArgs(s)...)
	args = append(args, "test", "-scheme", o.Scheme, "-sdk", "iphonesimulator", "-destination", "id="+o.UDID)
	r.Commands = prepareCommands(dir, ws, s, ep)
	r.Commands = append(r.Commands, ssh(ep, inWorkspace(ws, args...)))
	r.Output, e = c.execute(ctx, r.Commands, o.DryRun)
	return r, e
}
func StreamLogsCommand(ep config.Endpoint, udid, bundleID string, lines int) []string {
	if validateEndpoint(ep) != nil || udid == "" {
		return nil
	}
	if lines < 0 {
		lines = 0
	}
	args := []string{"xcrun", "simctl", "spawn", udid, "log"}
	if lines > 0 {
		args = append(args, "show", "--last", "1h")
	} else {
		args = append(args, "stream")
	}
	args = append(args, "--style", "compact")
	if bundleID != "" {
		args = append(args, "--predicate", "subsystem == "+strconv.Quote(bundleID)+" OR process == "+strconv.Quote(bundleID))
	}
	command := shellArgs(args)
	if lines > 0 {
		command += " | tail -n " + strconv.Itoa(lines)
	}
	return ssh(ep, command)
}
