package ecosystem

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"blackburn/internal/config"
)

var ErrNotKMP = errors.New("directory is not a Kotlin Multiplatform iOS project")

type KMPProject struct {
	SchemaVersion                                                int
	Dir, Name, IOSAppDir, Workspace, Project, Scheme, GradleTask string
	Targets                                                      []string
}
type KMPRunner struct {
	Run func(ctx context.Context, args, env []string) (string, error)
	Env []string
}
type KMPOptions struct {
	Target, Configuration, UDID, Scheme string
	Launch, DryRun                      bool
}
type KMPResult struct {
	SchemaVersion                                                      int
	Target, Configuration, Architecture, GradleTask, RemoteDir, Output string
	Commands                                                           [][]string
	DryRun                                                             bool
}

func DetectKMP(dir string) (KMPProject, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return KMPProject{}, err
	}
	p := KMPProject{SchemaVersion: 1, Dir: abs, Name: filepath.Base(abs)}
	plugin := regexp.MustCompile(`kotlin\s*\(\s*"multiplatform"\s*\)|org\.jetbrains\.kotlin\.multiplatform`)
	ios := regexp.MustCompile(`\b(iosX64|iosArm64|iosSimulatorArm64)\s*\(`)
	found := false
	for _, name := range []string{"build.gradle.kts", "build.gradle", "shared/build.gradle.kts", "shared/build.gradle", "composeApp/build.gradle.kts", "composeApp/build.gradle", "settings.gradle.kts"} {
		b, e := os.ReadFile(filepath.Join(abs, name))
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return p, e
		}
		// Gradle comments must not turn an unrelated project into a KMP project.
		source := regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`).ReplaceAllString(string(b), "")
		found = found || plugin.MatchString(source)
		for _, m := range ios.FindAllStringSubmatch(source, -1) {
			if !contains(p.Targets, m[1]) {
				p.Targets = append(p.Targets, m[1])
			}
			if p.GradleTask == "" && filepath.Dir(name) != "." {
				p.GradleTask = ":" + filepath.Dir(name) + ":"
			}
		}
	}
	if !found || len(p.Targets) == 0 {
		return p, ErrNotKMP
	}
	target := p.Targets[0]
	if contains(p.Targets, "iosX64") {
		target = "iosX64"
	}
	p.GradleTask += "linkDebugFramework" + strings.ToUpper(target[:1]) + target[1:]
	iosDir := filepath.Join(abs, "iosApp")
	if st, e := os.Stat(iosDir); e == nil && st.IsDir() {
		p.IOSAppDir = iosDir
		for _, ext := range []string{"xcworkspace", "xcodeproj"} {
			matches, e := filepath.Glob(filepath.Join(iosDir, "*."+ext))
			if e != nil {
				return p, e
			}
			if len(matches) > 0 {
				if ext == "xcworkspace" {
					p.Workspace = matches[0]
				} else {
					p.Project = matches[0]
				}
				if p.Scheme == "" {
					p.Scheme = strings.TrimSuffix(filepath.Base(matches[0]), "."+ext)
				}
			}
		}
		if p.Scheme == "" {
			p.Scheme = "iosApp"
		}
	}
	return p, nil
}
func contains(values []string, s string) bool {
	for _, v := range values {
		if v == s {
			return true
		}
	}
	return false
}
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func ssh(ep config.Endpoint, script string) []string {
	return []string{"ssh", "-o", "BatchMode=yes", "--", ep.SSH, "set -eu\n" + script}
}
func validateEndpoint(ep config.Endpoint) error {
	if ep.Provider != "macbox" && ep.Provider != "remote-mac" {
		return errors.New("endpoint must provide macOS over SSH")
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_@][A-Za-z0-9_.@-]*$`).MatchString(ep.SSH) {
		return errors.New("invalid SSH endpoint")
	}
	return nil
}
func execute(ctx context.Context, run func(context.Context, []string, []string) (string, error), env []string, commands [][]string, dry bool) (string, error) {
	if dry {
		return "", nil
	}
	if run == nil {
		run = func(ctx context.Context, args, env []string) (string, error) {
			c := exec.CommandContext(ctx, args[0], args[1:]...)
			c.Env = append(os.Environ(), env...)
			b, e := c.CombinedOutput()
			return string(b), e
		}
	}
	var output strings.Builder
	for _, args := range commands {
		out, e := run(ctx, args, env)
		output.WriteString(out)
		if e != nil {
			return output.String(), fmt.Errorf("%s: %w: %s", args[0], e, out)
		}
	}
	return output.String(), nil
}
func BuildKMP(ctx context.Context, ep config.Endpoint, info KMPProject, opts KMPOptions) (KMPResult, error) {
	return (KMPRunner{}).BuildKMP(ctx, ep, info, opts)
}
func (r KMPRunner) BuildKMP(ctx context.Context, ep config.Endpoint, info KMPProject, o KMPOptions) (KMPResult, error) {
	result := KMPResult{SchemaVersion: 1, DryRun: o.DryRun}
	if e := validateEndpoint(ep); e != nil {
		return result, e
	}
	if o.Target == "" {
		o.Target = "simulator"
	}
	if o.Configuration == "" {
		o.Configuration = "Debug"
	}
	if o.Target != "simulator" && o.Target != "device" {
		return result, errors.New("target must be simulator or device")
	}
	if o.Configuration != "Debug" && o.Configuration != "Release" {
		return result, errors.New("configuration must be Debug or Release")
	}
	if !filepath.IsAbs(info.Dir) || info.Dir == "/" {
		return result, errors.New("absolute project directory required")
	}
	if o.Launch && (o.Target != "simulator" || o.UDID == "" || (info.Workspace == "" && info.Project == "")) {
		return result, errors.New("launch requires an iOS app, simulator target and UDID")
	}
	arch := ep.Architecture
	if arch == "" {
		arch = "auto"
	}
	if arch != "auto" && arch != "x86_64" && arch != "arm64" {
		return result, errors.New("unsupported endpoint architecture")
	}
	target := "iosArm64"
	if o.Target == "simulator" {
		target = "iosX64"
		if arch == "arm64" {
			target = "iosSimulatorArm64"
		}
	}
	if !(arch == "auto" && o.Target == "simulator") && !contains(info.Targets, target) {
		return result, fmt.Errorf("project does not declare %s", target)
	}
	prefix := ""
	if n := strings.LastIndex(info.GradleTask, ":"); n >= 0 {
		prefix = info.GradleTask[:n+1]
	}
	sum := sha256.Sum256([]byte(info.Dir))
	remote := fmt.Sprintf(".blackburn/workspaces/kmp-%x", sum[:8])
	result.RemoteDir = "~/" + remote
	result.Target = o.Target
	result.Configuration = o.Configuration
	result.Architecture = arch
	task := prefix + "link" + o.Configuration + "Framework" + strings.ToUpper(target[:1]) + target[1:]
	script := "cd \"$HOME\"/" + quote(remote) + "\n"
	if arch == "auto" && o.Target == "simulator" {
		script += "case $(uname -m) in x86_64) target=iosX64;; arm64) target=iosSimulatorArm64;; *) exit 1;; esac\ncase \"$target\" in\n"
		for _, t := range info.Targets {
			script += quote(t) + ") ;;\n"
		}
		script += "*) echo 'project lacks simulator target' >&2; exit 1;; esac\n"
		task = prefix + "link" + o.Configuration + "FrameworkIos${target#ios}"
		script += "./gradlew " + quote(prefix+"link"+o.Configuration+"FrameworkIos") + "\"${target#ios}\"\n"
	} else {
		script += "./gradlew " + quote(task) + "\n"
	}
	result.GradleTask = task
	if info.Workspace != "" || info.Project != "" {
		path, flag := info.Workspace, "-workspace"
		if path == "" {
			path, flag = info.Project, "-project"
		}
		rel, e := filepath.Rel(info.Dir, path)
		if e != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return result, errors.New("Xcode project must be inside project directory")
		}
		scheme := o.Scheme
		if scheme == "" {
			scheme = info.Scheme
		}
		sdk, dest := "iphonesimulator", "generic/platform=iOS Simulator"
		if o.Target == "device" {
			sdk, dest = "iphoneos", "generic/platform=iOS"
		} else if o.UDID != "" {
			dest = "id=" + o.UDID
		}
		script += "set -- " + flag + " " + quote(filepath.ToSlash(rel)) + " -scheme " + quote(scheme) + " -configuration " + quote(o.Configuration) + " -sdk " + sdk + " -destination " + quote(dest) + " -derivedDataPath .blackburn-build\n"
		if o.Target == "simulator" {
			if arch == "auto" {
				script += "set -- \"$@\" \"ARCHS=$(uname -m)\"\n"
			} else {
				script += "set -- \"$@\" " + quote("ARCHS="+arch) + "\n"
			}
			script += "set -- \"$@\" CODE_SIGNING_ALLOWED=NO\n"
		}
		script += "xcodebuild \"$@\" build\n"
		if o.Launch {
			script += "xcodebuild \"$@\" -showBuildSettings -json > .blackburn-build/settings.json\n"
			script += `app=$(python3 -c 'import json,os; rows=json.load(open(".blackburn-build/settings.json")); apps=[os.path.join(r["buildSettings"]["TARGET_BUILD_DIR"],r["buildSettings"]["FULL_PRODUCT_NAME"]) for r in rows if r["buildSettings"].get("FULL_PRODUCT_NAME", "").endswith(".app")]; assert len(apps)==1, "expected one app"; print(apps[0])')` + "\n"
			script += "id=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' \"$app/Info.plist\")\nxcrun simctl install " + quote(o.UDID) + " \"$app\"\nxcrun simctl launch " + quote(o.UDID) + " \"$id\"\n"
		}
	}
	result.Commands = [][]string{ssh(ep, "mkdir -p \"$HOME\"/"+quote(remote)), {"rsync", "-az", "-e", "ssh -o BatchMode=yes", "--exclude=.git", "--exclude=.gradle", "--exclude=build", "--exclude=.blackburn-build", "--", info.Dir + "/", ep.SSH + ":" + remote + "/"}, ssh(ep, script)}
	var err error
	result.Output, err = execute(ctx, r.Run, r.Env, result.Commands, o.DryRun)
	return result, err
}
