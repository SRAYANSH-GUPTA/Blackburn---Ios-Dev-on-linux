package rn

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type Pipeline struct {
	Run      func(ctx context.Context, args, env []string) (string, error)
	Env      []string
	StateDir string
}
type PrebuildOptions struct{ Clean, Pods, RNFromSource, DryRun bool }
type BuildOptions struct {
	Configuration, Target, UDID, Scheme, Xcconfig string
	MetroPort                                     int
	RNFromSource, DryRun                          bool
}
type BuildPlan struct {
	SchemaVersion                                                                  int
	Flavor, Workspace, Scheme, Target, Configuration, BundleID, AppPath, RemoteDir string
	Commands                                                                       [][]string
	DryRun, Installed, Launched                                                    bool
}
type BuildResult = BuildPlan

func quote(s string) string      { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func remotePath(s string) string { return `"$HOME"/` + quote(strings.TrimPrefix(s, "~/")) }
func ssh(host, script string) []string {
	return []string{"ssh", "-o", "BatchMode=yes", host, "set -eu\nexport PATH=\"$HOME/.local/portable-ruby/current/bin:$HOME/.bun/bin:/opt/homebrew/bin:/usr/local/bin:$PATH\"\nfor d in \"$HOME\"/.local/share/gem/ruby/*/bin; do [ ! -d \"$d\" ] || export PATH=\"$d:$PATH\"; done\n" + script}
}

func (p Pipeline) execute(ctx context.Context, plan BuildPlan) (BuildPlan, error) {
	if plan.DryRun {
		return plan, nil
	}
	run := p.Run
	if run == nil {
		run = func(ctx context.Context, args, env []string) (string, error) {
			c := exec.CommandContext(ctx, args[0], args[1:]...)
			c.Env = append(os.Environ(), env...)
			b, e := c.CombinedOutput()
			return string(b), e
		}
	}
	for _, args := range plan.Commands {
		out, e := run(ctx, args, p.Env)
		if e != nil {
			return plan, fmt.Errorf("%s: %w\n%s", args[0], e, out)
		}
		for _, line := range strings.Split(out, "\n") {
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			switch k {
			case "APP_PATH":
				plan.AppPath = v
			case "BUNDLE_ID":
				plan.BundleID = v
			case "WORKSPACE":
				plan.Workspace = v
			case "SCHEME":
				plan.Scheme = v
			case "INSTALLED":
				plan.Installed = v == "1"
			case "LAUNCHED":
				plan.Launched = v == "1"
			}
		}
	}
	return plan, nil
}

func prepare(info ProjectInfo, host string, clean, dry bool) (BuildPlan, string, error) {
	plan := BuildPlan{SchemaVersion: 1, Flavor: info.Flavor, Scheme: info.Scheme, BundleID: info.BundleID, DryRun: dry}
	if !validHost(host) {
		return plan, "", errors.New("invalid SSH host")
	}
	if !filepath.IsAbs(info.Dir) || info.Dir == "/" {
		return plan, "", errors.New("project directory must be an absolute project path")
	}
	switch info.Flavor {
	case "expo-managed", "expo-bare", "bare-rn":
	default:
		return plan, "", errors.New("invalid React Native flavor")
	}
	root := info.Dir
	if info.Lockfile != "" {
		root = filepath.Dir(info.Lockfile)
		rel, e := filepath.Rel(root, info.Dir)
		if e != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return plan, "", errors.New("lockfile must be inside the project or an ancestor")
		}
	}
	rel, _ := filepath.Rel(root, info.Dir)
	plan.RemoteDir = "~/.blackburn/workspaces/" + projectKey(info.Dir)
	base := remotePath(plan.RemoteDir)
	app := base + "/" + quote(filepath.ToSlash(rel))
	script := "cd " + app + "\n"
	plan.Commands = append(plan.Commands, ssh(host, "mkdir -p "+base))
	args := []string{"rsync", "-a", "-e", "ssh -o BatchMode=yes"}
	for _, ex := range []string{"node_modules", ".git", ".expo", "android", "ios/Pods", "ios/build", ".dart_tool", ".blackburn-deps.sum", ".blackburn-build"} {
		args = append(args, "--exclude", ex)
	}
	if info.Flavor == "expo-managed" && (clean || info.IOSDir == "") {
		args = append(args, "--exclude", "ios/")
	}
	args = append(args, root+"/", host+":"+strings.TrimPrefix(plan.RemoteDir, "~/")+"/")
	plan.Commands = append(plan.Commands, args)
	lock := ""
	if info.Lockfile != "" {
		lock = filepath.Base(info.Lockfile)
	}
	install := "npm install --no-audit --no-fund"
	switch info.PackageManager {
	case "bun":
		install = "bun install --frozen-lockfile"
	case "pnpm":
		install = "corepack pnpm install --frozen-lockfile"
	case "yarn":
		install = "corepack yarn install --frozen-lockfile"
	case "npm", "":
		if lock != "" {
			install = "npm ci --no-audit --no-fund"
		}
	default:
		return plan, "", errors.New("unsupported package manager")
	}
	hashFiles := quote(filepath.ToSlash(filepath.Join(rel, "package.json")))
	if lock != "" {
		hashFiles = quote(lock) + " " + hashFiles
	}
	if rel != "." {
		hashFiles += " " + quote("package.json")
	}
	script = "cd " + base + "\nsum=$(cat " + hashFiles + " | shasum -a 256 | awk '{print $1}')\nif [ \"$sum\" != \"$(cat .blackburn-deps.sum 2>/dev/null || true)\" ] || [ ! -d node_modules ]; then\n" + install + "\nprintf '%s\\n' \"$sum\" > .blackburn-deps.sum\nfi\n" + script
	return plan, script, nil
}
func nativeScript(info ProjectInfo, o PrebuildOptions) string {
	s := "export LANG=en_US.UTF-8 CI=1 EXPO_NO_TELEMETRY=1\n"
	if o.RNFromSource {
		s += "export RCT_USE_PREBUILT_RNCORE=0 RCT_USE_RN_DEP=0\n"
	}
	if info.Flavor != "bare-rn" {
		s += "npx expo prebuild -p ios --no-install"
		if o.Clean {
			s += " --clean"
		}
		s += "\n"
	}
	if o.Pods {
		s += "(cd ios && pod install)\n"
	}
	return s
}
func (p Pipeline) Prebuild(ctx context.Context, info ProjectInfo, host string, o PrebuildOptions) (BuildPlan, error) {
	plan, s, e := prepare(info, host, o.Clean, o.DryRun)
	if e != nil {
		return plan, e
	}
	plan.Commands = append(plan.Commands, ssh(host, s+nativeScript(info, o)))
	return p.execute(ctx, plan)
}
func (p Pipeline) Build(ctx context.Context, info ProjectInfo, host string, o BuildOptions) (BuildResult, error) {
	plan, s, e := prepare(info, host, false, o.DryRun)
	if e != nil {
		return plan, e
	}
	if o.Configuration == "" {
		o.Configuration = "Debug"
	}
	if o.Target == "" {
		o.Target = "simulator"
	}
	if o.MetroPort == 0 {
		o.MetroPort = 8101
	}
	if o.MetroPort < 1 || o.MetroPort > 65535 {
		return plan, errors.New("invalid Metro port")
	}
	if o.Target != "simulator" && o.Target != "device" {
		return plan, errors.New("target must be simulator or device")
	}
	if o.Scheme == "" {
		o.Scheme = info.Scheme
	}
	plan.Scheme = o.Scheme
	plan.Target = o.Target
	plan.Configuration = o.Configuration
	s += nativeScript(info, PrebuildOptions{Pods: true, RNFromSource: o.RNFromSource}) + "cd ios\n"
	// The native project may only exist after Expo prebuild on the guest.
	s += "ws=$(find . -maxdepth 1 -name '*.xcworkspace' ! -name 'Pods.xcworkspace' | LC_ALL=C sort | head -1)\nproj=$(find . -maxdepth 1 -name '*.xcodeproj' ! -name 'Pods.xcodeproj' | LC_ALL=C sort | head -1)\n"
	s += "if [ -n \"$ws\" ]; then set -- -workspace \"$ws\"; else [ -n \"$proj\" ] || { echo 'no native Xcode project' >&2; exit 1; }; set -- -project \"$proj\"; fi\n"
	scheme := quote(o.Scheme)
	if info.Workspace == "" && info.Project == "" && o.Scheme == info.Scheme {
		s += "scheme=$(basename \"${ws:-$proj}\"); scheme=${scheme%.*}\n"
		scheme = `"$scheme"`
	}
	sdk, dest := "iphonesimulator", "generic/platform=iOS Simulator"
	if o.UDID != "" {
		dest = "id=" + o.UDID
	}
	if o.Target == "device" {
		sdk, dest = "iphoneos", "generic/platform=iOS"
	}
	s += "set -- \"$@\" -scheme " + scheme + " -configuration " + quote(o.Configuration) + " -sdk " + sdk + " -destination " + quote(dest) + " -derivedDataPath ../.blackburn-build ONLY_ACTIVE_ARCH=YES COMPILER_INDEX_STORE_ENABLE=NO RCT_METRO_PORT=" + strconv.Itoa(o.MetroPort) + "\n"
	if o.Xcconfig != "" {
		s += "set -- \"$@\" -xcconfig " + quote(o.Xcconfig) + "\n"
	}
	s += "xcodebuild \"$@\" build\nxcodebuild \"$@\" -showBuildSettings -json > ../.blackburn-build/settings.json\n"
	s += `app=$(python3 -c 'import json,os,sys; rows=json.load(open(sys.argv[1])); apps=[os.path.join(r["buildSettings"]["TARGET_BUILD_DIR"],r["buildSettings"]["FULL_PRODUCT_NAME"]) for r in rows if r["buildSettings"].get("FULL_PRODUCT_NAME", "").endswith(".app")]; assert len(apps)==1, "expected one application product"; print(apps[0])' ../.blackburn-build/settings.json)` + "\n"
	s += "id=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' \"$app/Info.plist\")\nprintf 'APP_PATH=%s\\nBUNDLE_ID=%s\\nWORKSPACE=%s\\nSCHEME=%s\\n' \"$app\" \"$id\" \"$ws\" " + scheme + "\n"
	if o.Target == "simulator" && o.UDID != "" {
		u := quote(o.UDID)
		s += "xcrun simctl install " + u + " \"$app\"\necho INSTALLED=1\n"
		if o.Configuration == "Debug" {
			s += "xcrun simctl spawn " + u + " defaults write \"$id\" RCT_jsLocation " + quote(fmt.Sprintf("127.0.0.1:%d", o.MetroPort)) + "\n"
		}
		s += "xcrun simctl launch " + u + " \"$id\"\necho LAUNCHED=1\n"
	}
	plan.Commands = append(plan.Commands, ssh(host, s))
	return p.execute(ctx, plan)
}
