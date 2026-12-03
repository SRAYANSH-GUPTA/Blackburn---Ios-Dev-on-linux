// Package toolchain inspects and provisions host and macOS guest development tools.
package toolchain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"blackburn/internal/config"
	"blackburn/internal/guest"
)

type Runner func(ctx context.Context, args, env []string) (string, error)
type Manager struct {
	Run            Runner
	Root           string
	Env            []string
	Home           string
	LookupHostTool func(string) (string, error)
}

var ErrIncompatibleArch = errors.New("incompatible Xcode architecture")

type ToolStatus struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Version  string `json:"version"`
	Path     string `json:"path"`
	Detail   string `json:"detail"`
	Required bool   `json:"required"`
}
type SDKInfo struct {
	CanonicalName string `json:"canonical_name"`
	DisplayName   string `json:"display_name"`
	Platform      string `json:"platform"`
	Version       string `json:"version"`
}
type RuntimeInfo struct {
	Name       string `json:"name"`
	Identifier string `json:"identifier"`
	Version    string `json:"version"`
	Available  bool   `json:"available"`
	Kind       string `json:"kind"`
}
type Report struct {
	SchemaVersion int           `json:"schema_version"`
	Host          []ToolStatus  `json:"host"`
	Guest         []ToolStatus  `json:"guest"`
	SDKs          []SDKInfo     `json:"sdks"`
	Runtimes      []RuntimeInfo `json:"runtimes"`
	Architecture  string        `json:"architecture"`
	SelectedXcode string        `json:"selected_xcode"`
	XcodeArches   []string      `json:"xcode_arches"`
	OK            bool          `json:"ok"`
	Warnings      []string      `json:"warnings"`
}
type SelectResult struct {
	SchemaVersion        int      `json:"schema_version"`
	XcodePath            string   `json:"xcode_path"`
	SelectedDeveloperDir string   `json:"selected_developer_dir"`
	Version              string   `json:"version"`
	Arches               []string `json:"arches"`
	LicenseOK            bool     `json:"license_ok"`
	FirstLaunchOK        bool     `json:"first_launch_ok"`
	DevToolsOK           bool     `json:"dev_tools_ok"`
}
type SyncOptions struct {
	Tools           bool   `json:"tools"`
	AppleTools      bool   `json:"apple_tools"`
	Pool            bool   `json:"pool"`
	XcodeXIP        string `json:"xcode_xip"`
	RuntimeDMG      string `json:"runtime_dmg"`
	DownloadRuntime bool   `json:"download_runtime"`
	DryRun          bool   `json:"dry_run"`
}
type SyncStep struct {
	Name        string   `json:"name"`
	Command     []string `json:"command"`
	Description string   `json:"description"`
}
type SyncPlan struct {
	SchemaVersion int        `json:"schema_version"`
	DryRun        bool       `json:"dry_run"`
	Endpoint      string     `json:"endpoint"`
	Steps         []SyncStep `json:"steps"`
	StagedFiles   []string   `json:"staged_files"`
	Executed      []string   `json:"executed"`
}

const guestEnv = `export PATH="$HOME/.local/portable-ruby/current/bin:$HOME/.local/share/gem/ruby/3.4.0/bin:$HOME/.blackburn/bin:/usr/local/bin:$PATH"; export LANG="${LANG:-en_US.UTF-8}"; `

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func validateEndpoint(ep config.Endpoint) error {
	if !ep.IsMacHost() {
		return fmt.Errorf("operation requires a macOS endpoint")
	}
	if ep.SSH == "" || strings.HasPrefix(ep.SSH, "-") || strings.ContainsAny(ep.SSH, " \t\r\n\x00") {
		return fmt.Errorf("invalid SSH endpoint %q", ep.SSH)
	}
	return nil
}
func (m *Manager) run(ctx context.Context, args []string) (string, error) {
	env := append(os.Environ(), m.Env...)
	if m.Run != nil {
		return m.Run(ctx, args, env)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = env
	b, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(b)), err
}
func (m *Manager) provisioner() guest.Provisioner {
	env := append(os.Environ(), m.Env...)
	return guest.Provisioner{Run: guest.Runner(m.Run), Env: env}
}
func ssh(ep config.Endpoint, cmd string) []string {
	return []string{"ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", ep.SSH, guestEnv + cmd}
}
func (m *Manager) guest(ctx context.Context, ep config.Endpoint, cmd string) (string, error) {
	out, err := m.run(ctx, ssh(ep, cmd))
	return strings.TrimSpace(out), err
}
func arches(out string) []string {
	known := []string{"x86_64", "arm64", "arm64e", "i386"}
	var words []string
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "Mach-O "); i >= 0 {
			line = line[i:]
		} else {
			// lipo -archs emits only architecture names; ignore file errors and filenames.
			valid := true
			for _, word := range strings.Fields(line) {
				valid = valid && contains(known, word)
			}
			if !valid {
				continue
			}
		}
		words = append(words, strings.FieldsFunc(line, func(r rune) bool { return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') })...)
	}
	var found []string
	for _, a := range known {
		if contains(words, a) {
			found = append(found, a)
		}
	}
	return found
}

func contains(ss []string, s string) bool {
	for _, v := range ss {
		if v == s {
			return true
		}
	}
	return false
}
func (m *Manager) xcodeArches(ctx context.Context, ep config.Endpoint, dev string) ([]string, error) {
	bin := quote(dev + "/usr/bin/xcodebuild")
	out, err := m.guest(ctx, ep, "lipo -archs "+bin+" 2>/dev/null || file "+bin)
	if err != nil {
		return nil, err
	}
	a := arches(out)
	if len(a) == 0 {
		err = fmt.Errorf("could not determine Xcode binary architectures: %s", out)
	}
	return a, err
}

func (m *Manager) Status(ctx context.Context, ep config.Endpoint) (Report, error) {
	r := Report{SchemaVersion: 1, OK: true, Host: []ToolStatus{}, Guest: []ToolStatus{}, SDKs: []SDKInfo{}, Runtimes: []RuntimeInfo{}, Warnings: []string{}}
	if err := validateEndpoint(ep); err != nil {
		return r, err
	}
	lookup := m.LookupHostTool
	if lookup == nil {
		lookup = exec.LookPath
	}
	for _, name := range []string{"bundled_xcross", "dart", "flutter", "node", "npm", "yarn", "pnpm", "bun", "rsync", "ssh"} {
		t := ToolStatus{Name: name, Required: name == "bundled_xcross" || name == "ssh" || name == "rsync"}
		var err error
		if name == "bundled_xcross" {
			t.Path = filepath.Join(m.Root, "bin", "xcross")
			var info os.FileInfo
			info, err = os.Stat(t.Path)
			if err == nil && (info.IsDir() || info.Mode()&0111 == 0) {
				err = fmt.Errorf("not executable")
			}
		} else {
			t.Path, err = lookup(name)
		}
		t.OK = err == nil
		if err != nil {
			t.Detail = err.Error()
		}
		r.Host = append(r.Host, t)
	}
	probe := func(name, cmd string, required bool) ToolStatus {
		out, err := m.guest(ctx, ep, cmd)
		t := ToolStatus{Name: name, Required: required, OK: err == nil && out != "", Version: out}
		if err != nil {
			t.Detail = err.Error() + ": " + out
		}
		return t
	}
	arch := probe("architecture", "uname -m", true)
	r.Architecture = arch.Version
	r.Guest = append(r.Guest, arch)
	selected := probe("xcode_select", "xcode-select -p", true)
	r.SelectedXcode = selected.Version
	r.Guest = append(r.Guest, selected)
	xcode := probe("xcode", "xcodebuild -version", true)
	if selected.OK {
		var err error
		r.XcodeArches, err = m.xcodeArches(ctx, ep, r.SelectedXcode)
		if err != nil {
			r.Warnings = append(r.Warnings, err.Error())
		}
	}
	if r.Architecture == "x86_64" {
		compatible := contains(r.XcodeArches, "x86_64")
		r.Guest = append(r.Guest, ToolStatus{Name: "x86_64_slice", Required: true, OK: compatible, Path: r.SelectedXcode + "/usr/bin/xcodebuild", Detail: strings.Join(r.XcodeArches, " ")})
		if !compatible {
			xcode.OK = false
			xcode.Detail = "Xcode lacks an x86_64 slice: Bad CPU type in executable; this Intel guest requires Xcode 26.6 with x86_64 support (arm64-only Xcode 27 cannot run)."
			r.Warnings = append(r.Warnings, xcode.Detail)
		}
	}
	r.Guest = append(r.Guest, xcode)
	sdk := probe("sdks", "xcodebuild -showsdks -json", true)
	var rawSDKs []struct {
		CanonicalName string `json:"canonicalName"`
		DisplayName   string `json:"displayName"`
		Platform      string `json:"platform"`
		PlatformPath  string `json:"platformPath"`
		SDKVersion    string `json:"sdkVersion"`
		Version       string `json:"version"`
	}
	if err := json.Unmarshal([]byte(sdk.Version), &rawSDKs); err != nil {
		sdk.OK = false
		sdk.Detail = "SDK list is empty or invalid JSON: " + err.Error()
	} else {
		for _, s := range rawSDKs {
			if s.CanonicalName == "" {
				continue
			}
			if s.SDKVersion == "" {
				s.SDKVersion = s.Version
			}
			if s.Platform == "" && s.PlatformPath != "" {
				s.Platform = strings.TrimSuffix(path.Base(s.PlatformPath), ".platform")
			}
			r.SDKs = append(r.SDKs, SDKInfo{s.CanonicalName, s.DisplayName, s.Platform, s.SDKVersion})
		}
		sdk.OK = sdk.OK && len(r.SDKs) > 0
	}
	r.Guest = append(r.Guest, sdk)
	r.Guest = append(r.Guest, probe("simctl", "xcrun --find simctl", true))
	runtime := probe("runtimes", "xcrun simctl list runtimes -j", true)
	var rawRuntimes struct {
		Runtimes []struct {
			Name       string `json:"name"`
			Identifier string `json:"identifier"`
			Version    string `json:"version"`
			Available  bool   `json:"isAvailable"`
		} `json:"runtimes"`
	}
	if err := json.Unmarshal([]byte(runtime.Version), &rawRuntimes); err != nil {
		runtime.OK = false
		runtime.Detail = "Runtime list is empty or invalid JSON: " + err.Error()
	} else {
		available := false
		for _, v := range rawRuntimes.Runtimes {
			kind, _, _ := strings.Cut(strings.TrimPrefix(v.Identifier, "com.apple.CoreSimulator.SimRuntime."), "-")
			r.Runtimes = append(r.Runtimes, RuntimeInfo{v.Name, v.Identifier, v.Version, v.Available, kind})
			available = available || v.Available
		}
		runtime.OK = runtime.OK && available
	}
	r.Guest = append(r.Guest, runtime)
	for _, p := range []struct {
		name, cmd string
		required  bool
	}{
		{"swiftc", "xcrun --find swiftc && swiftc --version", true},
		{"node", "node -v", false}, {"ruby", `"$HOME/.local/portable-ruby/current/bin/ruby" -v`, false},
		{"pod", "pod --version", false}, {"xcodeproj", `ruby -rxcodeproj -e 'puts Xcodeproj::VERSION'`, false},
		{"xcodegen", "xcodegen --version", false}, {"fastlane", "FASTLANE_SKIP_UPDATE_CHECK=1 FASTLANE_HIDE_CHANGELOG=1 fastlane --version", false}, {"altool", "xcrun altool --version", false},
	} {
		r.Guest = append(r.Guest, probe(p.name, p.cmd, p.required))
	}
	for _, group := range [][]ToolStatus{r.Host, r.Guest} {
		for _, t := range group {
			if t.Required && !t.OK {
				r.OK = false
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	return r, nil
}

func (m *Manager) SelectXcode(ctx context.Context, ep config.Endpoint, xcodeAppPath string) (SelectResult, error) {
	r := SelectResult{SchemaVersion: 1}
	if err := validateEndpoint(ep); err != nil {
		return r, err
	}
	if xcodeAppPath == "" || strings.ContainsFunc(xcodeAppPath, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return r, fmt.Errorf("invalid Xcode application path")
	}
	app := path.Clean(xcodeAppPath)
	if !strings.HasPrefix(app, "/Applications/") || !strings.HasSuffix(app, ".app") {
		return r, fmt.Errorf("Xcode path must be /Applications/*.app")
	}
	r.XcodePath = app
	r.SelectedDeveloperDir = app + "/Contents/Developer"
	arch, err := m.guest(ctx, ep, "uname -m")
	if err != nil {
		return r, err
	}
	if arch != "x86_64" && arch != "arm64" {
		return r, fmt.Errorf("unknown guest architecture %q", arch)
	}
	r.Arches, err = m.xcodeArches(ctx, ep, r.SelectedDeveloperDir)
	if err != nil {
		return r, err
	}
	if arch == "x86_64" && !contains(r.Arches, "x86_64") {
		return r, fmt.Errorf("%w: %s lacks x86_64; use Xcode 26.6 to avoid Bad CPU type in executable", ErrIncompatibleArch, app)
	}
	if _, err = m.guest(ctx, ep, "sudo -n xcode-select -s "+quote(r.SelectedDeveloperDir)); err != nil {
		return r, err
	}
	for _, p := range []struct {
		cmd string
		ok  *bool
	}{
		{"xcodebuild -license check || sudo -n xcodebuild -license accept", &r.LicenseOK},
		{"xcodebuild -checkFirstLaunchStatus || sudo -n xcodebuild -runFirstLaunch", &r.FirstLaunchOK},
	} {
		if _, err = m.guest(ctx, ep, p.cmd); err != nil {
			return r, err
		}
		*p.ok = true
	}
	out, err := m.guest(ctx, ep, "DevToolsSecurity -status")
	r.DevToolsOK = err == nil && strings.Contains(strings.ToLower(out), "enabled")
	if err != nil {
		return r, err
	}
	r.Version, err = m.guest(ctx, ep, "xcodebuild -version")
	return r, err
}

func (m *Manager) Sync(ctx context.Context, ep config.Endpoint, opts SyncOptions) (SyncPlan, error) {
	p := SyncPlan{SchemaVersion: 1, DryRun: opts.DryRun, Endpoint: ep.SSH, Steps: []SyncStep{}, StagedFiles: []string{}, Executed: []string{}}
	if err := validateEndpoint(ep); err != nil {
		return p, err
	}
	add := func(name, desc string, args []string) { p.Steps = append(p.Steps, SyncStep{name, args, desc}) }
	add("prepare", "Create Blackburn guest downloads directory", ssh(ep, "mkdir -p ~/.blackburn/downloads"))
	provisioner := m.provisioner()
	staged := make([]string, 2)
	localFiles := make([]string, 2)
	for i, f := range []string{opts.XcodeXIP, opts.RuntimeDMG} {
		if f == "" {
			continue
		}
		if strings.HasPrefix(f, "~/") {
			home := m.Home
			if home == "" {
				var err error
				home, err = os.UserHomeDir()
				if err != nil {
					return p, err
				}
			}
			f = filepath.Join(home, f[2:])
		}
		f, err := filepath.Abs(f)
		if err != nil {
			return p, err
		}
		if strings.ContainsAny(f, "\r\n\x00") {
			return p, fmt.Errorf("invalid staging path")
		}
		stage, err := provisioner.StagePlan(ep, f)
		if err != nil {
			return p, err
		}
		localFiles[i], staged[i] = f, stage.RemotePath
		p.StagedFiles = append(p.StagedFiles, stage.RemotePath)
		add([]string{"stage_xcode", "stage_runtime"}[i], "Stage "+filepath.Base(f)+" outside macOS protected folders", stage.Commands[1])
	}
	add("sync_guest", "Deploy embedded Blackburn guest helper", ssh(ep, "install embedded Blackburn guest helper"))
	guestStep := func(name string, args ...string) {
		parts := make([]string, len(args))
		for i, arg := range args {
			parts[i] = quote(arg)
		}
		add(name, "Run Blackburn guest helper "+strings.Join(args, " "), ssh(ep, `"$HOME/.blackburn/blackburn-guest" `+strings.Join(parts, " ")))
	}
	if opts.Tools {
		guestStep("tools", "tools")
	}
	if opts.AppleTools {
		guestStep("apple-tools", "apple-tools")
	}
	if staged[0] != "" {
		guestStep("xcode", "xcode", staged[0])
	}
	if staged[1] != "" {
		guestStep("runtime", "runtime", staged[1])
	} else if opts.DownloadRuntime {
		guestStep("runtime", "runtime")
	}
	if opts.Pool {
		guestStep("pool", "pool", "create")
	}
	if opts.DryRun {
		return p, nil
	}
	// Validate every input before starting any transfers or guest mutations.
	for _, f := range localFiles {
		if f == "" {
			continue
		}
		info, err := os.Stat(f)
		if err != nil {
			return p, err
		}
		if !info.Mode().IsRegular() {
			return p, fmt.Errorf("staging source is not a regular file: %s", f)
		}
	}
	if out, err := m.run(ctx, p.Steps[0].Command); err != nil {
		return p, fmt.Errorf("prepare: %w: %s", err, out)
	}
	p.Executed = append(p.Executed, "prepare")
	for i, local := range localFiles {
		if local == "" {
			continue
		}
		if _, err := provisioner.StageFile(ctx, ep, local); err != nil {
			return p, fmt.Errorf("%s: %w", p.Steps[1+i].Name, err)
		}
		p.Executed = append(p.Executed, p.Steps[1+i].Name)
	}
	if err := provisioner.Deploy(ctx, ep); err != nil {
		return p, fmt.Errorf("sync_guest: %w", err)
	}
	p.Executed = append(p.Executed, "sync_guest")
	stepIndex := 1 + len(p.StagedFiles) + 1
	for _, step := range p.Steps[stepIndex:] {
		var command []string
		switch step.Name {
		case "tools":
			command = []string{"tools"}
		case "apple-tools":
			command = []string{"apple-tools"}
		case "xcode":
			command = []string{"xcode", staged[0]}
		case "runtime":
			if staged[1] != "" {
				command = []string{"runtime", staged[1]}
			} else {
				command = []string{"runtime"}
			}
		case "pool":
			command = []string{"pool", "create"}
		}
		if _, err := provisioner.RunGuest(ctx, ep, command...); err != nil {
			return p, fmt.Errorf("%s: %w", step.Name, err)
		}
		p.Executed = append(p.Executed, step.Name)
	}
	return p, nil
}

func (m *Manager) Repair(ctx context.Context, ep config.Endpoint, dryRun bool) ([]string, error) {
	commands := []string{"blackburn-guest base (METAL_ERROR_MODE, DevToolsSecurity, first launch)"}
	if err := validateEndpoint(ep); err != nil {
		return commands, err
	}
	if dryRun {
		return commands, nil
	}
	if _, err := m.provisioner().RunGuest(ctx, ep, "base"); err != nil {
		return commands, fmt.Errorf("repair guest base: %w", err)
	}
	return commands, nil
}
