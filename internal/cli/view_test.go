package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"blackburn/internal/config"
)

func TestViewerParsing(t *testing.T) {
	for alias, want := range map[string]string{"none": "none", "native": "native", "studio": "native", "local": "native"} {
		got, e := normalizeViewer(alias)
		if e != nil || got != want {
			t.Fatalf("%s: %s %v", alias, got, e)
		}
	}
	for _, args := range [][]string{{"set"}, {"set", "bad"}, {"set", "stream"}, {"set", "browser-desktop"}, {"get", "extra"}, {"detach", "--allow-restart"}, {"set", "none", "extra"}, {"--wat"}} {
		a, _, calls := testApp(t)
		if exit := a.Main(append([]string{"view"}, args...)); exit != 2 {
			t.Fatalf("%v: exit %d", args, exit)
		}
		if len(*calls) != 0 {
			t.Fatal("invalid arguments invoked provider", *calls)
		}
	}
	a, out, calls := testApp(t)
	if a.Main([]string{"view", "list"}) != 0 {
		t.Fatal(a.Err)
	}
	for _, v := range []string{"none", "native", "studio", "local"} {
		if !strings.Contains(out.String(), v) {
			t.Fatal(out.String())
		}
	}
	if out.String() != "none\nnative (studio, local)\n" {
		t.Fatal(out.String())
	}
	if len(*calls) != 0 {
		t.Fatal(*calls)
	}
}

func TestTransitionPlanning(t *testing.T) {
	base := config.Defaults().Profiles["studio"]
	for _, tc := range []struct {
		name    string
		edit    func(*config.Profile)
		restart bool
	}{
		{"unchanged", func(*config.Profile) {}, false},
		{"memory", func(p *config.Profile) { p.Memory++ }, true},
		{"cpus", func(p *config.Profile) { p.CPUs++ }, true},
		{"wayland", func(p *config.Profile) { p.Presentation = "none"; p.Window = false }, true},
		{"window", func(p *config.Profile) { p.Window = false; p.Presentation = "none" }, true},
		{"display", func(p *config.Profile) { p.Display = "640x480" }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := base
			tc.edit(&target)
			plan, e := PlanTransition(base, target)
			if e != nil || plan.Restart != tc.restart {
				t.Fatal(plan, e)
			}
		})
	}
	target := base
	target.Endpoint = "lan_mac"
	if _, e := PlanTransition(base, target); e == nil {
		t.Fatal("cross endpoint accepted")
	}
}

func managedView(t *testing.T, mode string) (*App, string, *[][]string) {
	a, _, calls := testApp(t)
	socket := filepath.Join(t.TempDir(), "wayland-test")
	if err := syscall.Mknod(socket, syscall.S_IFSOCK|0600, 0); err != nil {
		t.Fatal(err)
	}
	a.Env = append(a.Env, "WAYLAND_DISPLAY="+socket)
	c := config.Defaults()
	s := Session{Mode: mode, Profile: c.Profiles[mode], Endpoint: c.Endpoints["local"], Stage: "SIM_READY", Device: "SIM-1"}
	if err := a.save(s); err != nil {
		t.Fatal(err)
	}
	path := a.vmPaths(c).ViewStatePath()
	state := "hidden\n"
	viewerCap := "headless\n"
	if s.Profile.Presentation == "native" {
		state = "visible\n"
		viewerCap = "native\n"
	}
	if err := os.WriteFile(path, []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.vmPaths(c).ViewerCapabilityPath(), []byte(viewerCap), 0600); err != nil {
		t.Fatal(err)
	}
	return a, path, calls
}

func readViewer(t *testing.T, path string) string {
	t.Helper()
	state, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(state)) == "visible" {
		return "native"
	}
	return "none"
}

func writeViewer(t *testing.T, path, viewer string) {
	t.Helper()
	state := "hidden\n"
	if viewer == "native" {
		state = "visible\n"
	}
	if err := os.WriteFile(path, []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestDetachAndReattachPreserveExecution(t *testing.T) {
	for _, mode := range []string{"studio"} {
		t.Run(mode, func(t *testing.T) {
			a, viewPath, calls := managedView(t, mode)
			if a.Main([]string{"view", "detach"}) != 0 {
				t.Fatal(a.Err)
			}
			if got := readViewer(t, viewPath); got != "none" {
				t.Fatal(got)
			}
			s, _ := a.session()
			if s.Device != "SIM-1" || s.Stage != "SIM_READY" || s.Profile != config.Defaults().Profiles[mode] {
				t.Fatal(s)
			}
			if a.Main([]string{"view", "set", "none"}) != 0 {
				t.Fatal(a.Err)
			}
			for _, call := range *calls {
				v := strings.Join(call, " ")
				if strings.Contains(v, "shutdown") || strings.HasSuffix(v, " up") || strings.Contains(v, " stop") {
					t.Fatal("execution changed", v)
				}
			}
			if a.Main([]string{"view", "set", "native"}) != 0 {
				t.Fatal(a.Err)
			}
		})
	}
}

func TestViewerStatusObservation(t *testing.T) {
	a, viewPath, _ := managedView(t, "studio")
	for _, v := range []string{"none", "native"} {
		writeViewer(t, viewPath, v)
		// A fresh buffer is needed for each versioned JSON response.
		b := new(strings.Builder)
		a.Out = b
		if a.Main([]string{"status", "--json"}) != 0 {
			t.Fatal(a.Err)
		}
		var result map[string]any
		if e := json.Unmarshal([]byte(b.String()), &result); e != nil {
			t.Fatal(e)
		}
		if result["viewer_type"] != v {
			t.Fatal(result)
		}
		b.Reset()
		if a.Main([]string{"view", "get"}) != 0 || b.String() != v+"\n" {
			t.Fatal(b.String(), a.Err)
		}
	}
}

func TestRestartPermissionAndCapabilitiesBeforeMutation(t *testing.T) {
	a, _, calls := managedView(t, "headless")
	if a.Main([]string{"view", "set", "native"}) != 6 {
		t.Fatal(a.Err)
	}
	for _, args := range *calls {
		if strings.HasSuffix(strings.Join(args, " "), " up") {
			t.Fatal(args)
		}
	}
	if _, e := os.Stat(filepath.Join(a.StateDir, "view-transition.json")); !os.IsNotExist(e) {
		t.Fatal("journal changed without restart permission")
	}
	baseRun := a.Run
	a.Run = func(context.Context, []string, []string) (string, error) { return "", errors.New("unpatched") }
	if a.Main([]string{"view", "set", "native", "--allow-restart"}) == 0 {
		t.Fatal("unpatched viewer accepted")
	}
	a.Run = baseRun
	_ = os.Remove(a.vmPaths(config.Defaults()).CapabilitiesPath())
	if exit := a.Main([]string{"view", "set", "native", "--allow-restart"}); exit != 3 {
		t.Fatalf("expected missing runtime capability exit 3, got %d (%v)", exit, a.Err)
	}
}

func TestLiveViewerDetachUpdatesNativeState(t *testing.T) {
	a, viewPath, _ := managedView(t, "studio")
	if a.Main([]string{"view", "detach"}) != 0 {
		t.Fatal(a.Err)
	}
	if got := readViewer(t, viewPath); got != "none" {
		t.Fatal("viewer state:", got)
	}
	s, err := a.session()
	if err != nil || s.Viewer != "none" || s.Device != "SIM-1" {
		t.Fatal(s, err)
	}
	b, err := os.ReadFile(filepath.Join(a.StateDir, "view-transition.json"))
	if err != nil || !strings.Contains(string(b), "committed") {
		t.Fatal(string(b), err)
	}
}

func TestGracefulViewerRestartRestoresLease(t *testing.T) {
	a, viewPath, calls := managedView(t, "headless")
	a.AvailableMiB = func() int64 { return 100000 }
	path := filepath.Join(a.vmPaths(config.Defaults()).VMDir, "vm.toml")
	if e := config.Atomic(path, []byte("cpus=4\nmemory_mib=5120\n")); e != nil {
		t.Fatal(e)
	}
	run := a.Run
	running := true
	a.Run = func(ctx context.Context, args, env []string) (string, error) {
		v := strings.Join(args, " ")
		switch {
		case strings.HasSuffix(v, "sudo -n shutdown -h now"):
			running = false
		case strings.Contains(v, "reims-ctl list"):
			if running {
				return "mac running\n", nil
			}
			return "mac stopped\n", nil
		case strings.Contains(v, "reims-ctl start mac"):
			running = true
		}
		return run(ctx, args, env)
	}
	if a.Main([]string{"view", "set", "native", "--allow-restart"}) != 0 {
		t.Fatal(a.Err)
	}
	s, _ := a.session()
	if s.Device != "SIM-1" || s.Stage != "SIM_READY" || s.Profile.Memory != 5120 || s.Profile.CPUs != 4 || s.Profile.Presentation != "native" || readViewer(t, viewPath) != "native" {
		t.Fatal(s)
	}
	all := ""
	for _, call := range *calls {
		all += strings.Join(call, " ") + "\n"
	}
	for _, want := range []string{"simctl shutdown 'SIM-1'", "shutdown -h now", "bootstatus 'SIM-1' -b"} {
		if !strings.Contains(all, want) {
			t.Fatal(want, all)
		}
	}
	if strings.Contains(all, "--force") {
		t.Fatal(all)
	}
}

func TestRestartShutdownTimeoutNeverForcesOrRetries(t *testing.T) {
	a, _, calls := managedView(t, "headless")
	a.Timeout = 1
	if a.Main([]string{"view", "set", "native", "--allow-restart"}) != 5 {
		t.Fatal(a.Err)
	}
	shutdowns := 0
	for _, args := range *calls {
		v := strings.Join(args, " ")
		if strings.Contains(v, "shutdown -h now") {
			shutdowns++
		}
		if strings.Contains(v, "--force") || strings.Contains(v, "reims-ctl start mac") || strings.Contains(v, "docker stop") {
			t.Fatal("timeout mutated execution", v)
		}
	}
	if shutdowns != 1 {
		t.Fatal("shutdown retried", shutdowns)
	}
	s, _ := a.session()
	if s.Device != "SIM-1" || s.Stage != "QUIESCING" {
		t.Fatal(s)
	}
}

func TestRestartFailureRecoversPreviousProfileOnce(t *testing.T) {
	a, viewPath, _ := managedView(t, "headless")
	a.AvailableMiB = func() int64 { return 100000 }
	path := filepath.Join(a.vmPaths(config.Defaults()).VMDir, "vm.toml")
	if e := config.Atomic(path, []byte("cpus=4\nmemory_mib=5120\n")); e != nil {
		t.Fatal(e)
	}
	run := a.Run
	running := true
	starts := 0
	a.Run = func(ctx context.Context, args, env []string) (string, error) {
		v := strings.Join(args, " ")
		switch {
		case strings.HasSuffix(v, "sudo -n shutdown -h now"):
			running = false
		case strings.Contains(v, "reims-ctl list"):
			if running {
				return "mac running\n", nil
			}
			return "mac stopped\n", nil
		case strings.Contains(v, "reims-ctl start mac"):
			starts++
			if starts == 1 {
				return "", errors.New("new presentation failed")
			}
			running = true
		}
		return run(ctx, args, env)
	}
	if a.Main([]string{"view", "set", "native", "--allow-restart"}) != 5 {
		t.Fatal(a.Err)
	}
	if starts != 2 || !running {
		t.Fatal("bounded recovery failed", starts, running)
	}
	s, _ := a.session()
	if s.Profile != config.Defaults().Profiles["headless"] || s.Device != "SIM-1" || s.Stage != "SIM_READY" || readViewer(t, viewPath) != "none" {
		t.Fatal(s)
	}
	b, _ := os.ReadFile(filepath.Join(a.StateDir, "view-transition.json"))
	if !strings.Contains(string(b), "rolled_back") {
		t.Fatal(string(b))
	}
}

func TestFailedQuiesceDoesNotShutdownAgain(t *testing.T) {
	a, _, calls := managedView(t, "headless")
	run := a.Run
	a.Run = func(ctx context.Context, args, env []string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "simctl shutdown") {
			return "", errors.New("simulator busy")
		}
		return run(ctx, args, env)
	}
	if a.Main([]string{"view", "set", "native", "--allow-restart"}) != 5 {
		t.Fatal(a.Err)
	}
	for _, args := range *calls {
		v := strings.Join(args, " ")
		if strings.Contains(v, "shutdown -h") || strings.Contains(v, "reims-ctl start mac") {
			t.Fatal("quiesce failure restarted guest", v)
		}
	}
}
