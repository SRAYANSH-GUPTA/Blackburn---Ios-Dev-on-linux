package guest

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"blackburn/internal/config"
)

var testEndpoint = config.Endpoint{Provider: "remote-mac", SSH: "build-mac"}

func isolatedProvisioner(t *testing.T, run Runner) Provisioner {
	t.Helper()
	return Provisioner{Run: run, Env: []string{"HOME=" + t.TempDir()}}
}

func assertSSHControl(t *testing.T, args []string, endpoint string) string {
	t.Helper()
	joined := strings.Join(args, " ")
	for _, want := range []string{"ControlMaster=auto", "ControlPersist=300"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("SSH args missing %q: %v", want, args)
		}
	}
	separator := -1
	controlPath := ""
	for i, arg := range args {
		if arg == "--" {
			separator = i
		}
		if strings.HasPrefix(arg, "ControlPath=") {
			controlPath = strings.TrimPrefix(arg, "ControlPath=")
		}
	}
	if separator < 0 || separator+1 >= len(args) || args[separator+1] != endpoint {
		t.Fatalf("SSH args do not terminate options before endpoint %q: %v", endpoint, args)
	}
	assertPrivateControlPath(t, controlPath)
	return controlPath
}

func assertPrivateControlPath(t *testing.T, path string) {
	t.Helper()
	if path == "" || !filepath.IsAbs(path) || len(path) > 100 {
		t.Fatalf("invalid SSH ControlPath %q (length %d)", path, len(path))
	}
	info, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat SSH control directory: %v", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0700 {
		t.Fatalf("SSH control directory is not a private 0700 directory: %s (%v)", filepath.Dir(path), info.Mode())
	}
}

func TestEmbeddedScriptAndBash32Syntax(t *testing.T) {
	body := Script()
	if len(body) == 0 || !strings.HasPrefix(string(body), "#!/bin/bash") {
		t.Fatalf("Script() is empty or has no bash shebang")
	}
	cmd := exec.Command("bash", "-n")
	cmd.Stdin = strings.NewReader(string(body))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bash -n: %v: %s", err, out)
	}
	text := string(body)
	for _, forbidden := range []string{"declare -A", "mapfile", "readlink -f", "${var,,}", "${name,,}"} {
		if strings.Contains(text, forbidden) {
			t.Errorf("script uses Bash feature incompatible with 3.2: %q", forbidden)
		}
	}
	if strings.Contains(strings.ToLower(text), "mac"+"box") {
		t.Fatal("embedded guest script contains a forbidden legacy reference")
	}
	if ScriptVersion() == "" || ScriptVersion() == "0000000000000000" {
		t.Fatalf("invalid script version %q", ScriptVersion())
	}
}

func TestDeployAndRunGuest(t *testing.T) {
	var calls [][]string
	hostRuntime := filepath.Join(t.TempDir(), "host-runtime")
	t.Setenv("XDG_RUNTIME_DIR", hostRuntime)
	p := isolatedProvisioner(t, func(_ context.Context, args, _ []string) (string, error) {
		calls = append(calls, append([]string(nil), args...))
		return "", nil
	})
	if err := p.Deploy(context.Background(), testEndpoint); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("Deploy made %d calls", len(calls))
	}
	controlPath := assertSSHControl(t, calls[0], testEndpoint.SSH)
	if strings.HasPrefix(controlPath, hostRuntime+string(os.PathSeparator)) {
		t.Fatalf("SSH ControlPath used host XDG_RUNTIME_DIR: %s", controlPath)
	}
	if _, err := os.Stat(hostRuntime); !os.IsNotExist(err) {
		t.Fatalf("host XDG_RUNTIME_DIR was touched: stat err = %v", err)
	}
	remote := calls[0][len(calls[0])-1]
	encoded := base64.StdEncoding.EncodeToString(Script())
	for _, want := range []string{".blackburn/blackburn-guest", "chmod 0755", "mv -f", encoded, ScriptVersion()} {
		if !strings.Contains(remote, want) {
			t.Errorf("Deploy remote command missing %q", want)
		}
	}
	if strings.Contains(remote, "mac"+"box") {
		t.Fatal("Deploy command contains a legacy path reference")
	}

	calls = nil
	checks := 0
	p.Run = func(_ context.Context, args, _ []string) (string, error) {
		calls = append(calls, append([]string(nil), args...))
		if strings.Contains(args[len(args)-1], "test -x") {
			checks++
			return "", os.ErrNotExist
		}
		return "guest output", nil
	}
	out, err := p.RunGuest(context.Background(), testEndpoint, "xcode", "/tmp/Xcode's archive.xip", "$(touch bad)")
	if err != nil || out != "guest output" {
		t.Fatalf("RunGuest = %q, %v", out, err)
	}
	if checks != 1 || len(calls) != 3 {
		t.Fatalf("RunGuest calls = %d (%d checks), want check/deploy/run", len(calls), checks)
	}
	for _, args := range calls {
		if got := assertSSHControl(t, args, testEndpoint.SSH); got != controlPath {
			t.Fatalf("RunGuest ControlPath = %q, want %q", got, controlPath)
		}
	}
	last := calls[2][len(calls[2])-1]
	if !strings.Contains(last, `"$HOME/.blackburn/blackburn-guest" 'xcode' '/tmp/Xcode'"'"'s archive.xip' '$(touch bad)'`) {
		t.Fatalf("RunGuest did not safely quote args: %s", last)
	}
}

func TestStageFilePlanAndExecution(t *testing.T) {
	source := filepath.Join(t.TempDir(), "Xcode ' archive.xip")
	if err := os.WriteFile(source, []byte("xip"), 0600); err != nil {
		t.Fatal(err)
	}
	p := isolatedProvisioner(t, nil)
	plan, err := p.StagePlan(testEndpoint, source)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Commands) != 2 || !strings.Contains(plan.Commands[0][len(plan.Commands[0])-1], "mkdir") || plan.Commands[1][0] != "rsync" || plan.RemotePath != "~/.blackburn/downloads/Xcode ' archive.xip" {
		t.Fatalf("unexpected stage plan: %#v", plan)
	}
	sshCommand := plan.Commands[1][3]
	for _, want := range []string{"ControlMaster=auto", "ControlPersist=300", "ControlPath="} {
		if !strings.Contains(sshCommand, want) {
			t.Fatalf("rsync SSH command missing %q: %s", want, sshCommand)
		}
	}
	marker := strings.Index(sshCommand, "ControlPath=")
	if marker < 0 {
		t.Fatalf("could not read rsync SSH ControlPath: %s", sshCommand)
	}
	pathStart := marker + len("ControlPath=")
	pathEnd := strings.Index(sshCommand[pathStart:], "'")
	if pathEnd < 0 {
		t.Fatalf("could not read rsync SSH ControlPath: %s", sshCommand)
	}
	assertPrivateControlPath(t, sshCommand[pathStart:pathStart+pathEnd])
	if plan.Commands[1][4] != "--" || !strings.HasPrefix(plan.Commands[1][6], testEndpoint.SSH+":") {
		t.Fatalf("rsync target is not after its option separator: %v", plan.Commands[1])
	}
	var calls int
	p.Run = func(_ context.Context, args, _ []string) (string, error) {
		calls++
		if calls == 1 && !strings.Contains(args[len(args)-1], "mkdir") {
			t.Fatal("remote download directory was not created before rsync")
		}
		if calls == 2 && args[0] != "rsync" {
			t.Fatal("rsync was not second")
		}
		return "", nil
	}
	got, err := p.StageFile(context.Background(), testEndpoint, source)
	if err != nil || got != plan.RemotePath || calls != 2 {
		t.Fatalf("StageFile = %q, %v, calls=%d", got, err, calls)
	}
	if _, err := p.StagePlan(testEndpoint, t.TempDir()); err == nil {
		t.Fatal("accepted directory stage source")
	}
}

func TestPrewarmAndEndpointValidation(t *testing.T) {
	var calls [][]string
	p := isolatedProvisioner(t, func(_ context.Context, args, _ []string) (string, error) {
		calls = append(calls, append([]string(nil), args...))
		if strings.Contains(args[len(args)-1], "test -x") {
			return "", nil
		}
		return "ready", nil
	})
	out, err := p.Prewarm(context.Background(), testEndpoint)
	if err != nil || out != "ready" || len(calls) != 2 || !strings.Contains(calls[1][len(calls[1])-1], `"$HOME/.blackburn/blackburn-guest" 'prewarm'`) {
		t.Fatalf("Prewarm = %q, %v, calls=%v", out, err, calls)
	}
	for _, ssh := range []string{"", "-bad", "two hosts", "host\nname", "host;whoami"} {
		if err := p.Deploy(context.Background(), config.Endpoint{SSH: ssh}); err == nil {
			t.Errorf("Deploy accepted endpoint %q", ssh)
		}
	}
}

func TestScriptHasExpectedProvisioningEntrypoints(t *testing.T) {
	text := string(Script())
	for _, want := range []string{
		"sudo -n pmset -a sleep 0 displaysleep 0 disksleep 0",
		"METAL_ERROR_MODE -int 5",
		"github.com/MobAI-App/simslim/cmd/simslim@latest",
		"agent-device@0.21.31",
		"xcodebuild -downloadPlatform iOS",
		`simslim" on`,
		"/Library/GPUBundles/reims-graphics.bundle",
		"/Library/Extensions/ReimsGraphics.kext",
		"/Library/Extensions/Graft.kext",
		"AppleParavirtGPUMetalIOGPUFamily.bundle/Contents/MacOS/AppleParavirtGPUMetalIOGPUFamily",
		"shasum -a 256",
		"xcrun simctl list devices --json",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("embedded script missing %q", want)
		}
	}
}
