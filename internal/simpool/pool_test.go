package simpool

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"blackburn/internal/config"
)

func devicesJSON(devices ...Device) string {
	listed := deviceList{Devices: map[string][]Device{"iOS Simulator": devices}}
	b, _ := json.Marshal(listed)
	return string(b)
}

func manager(t *testing.T, project, listed string) (*Manager, *[]string, *sync.Mutex) {
	t.Helper()
	commands := make([]string, 0)
	mu := &sync.Mutex{}
	m := &Manager{
		Endpoint: config.Endpoint{Provider: "remote-mac", SSH: "build-mac"},
		StateDir: filepath.Join(t.TempDir(), "state"), ProjectDir: project, KeepFrontend: true,
	}
	m.Run = func(_ context.Context, args, _ []string) (string, error) {
		script := args[len(args)-1]
		mu.Lock()
		if args[0] == "rsync" {
			commands = append(commands, strings.Join(args, "\x00"))
		} else {
			commands = append(commands, script)
		}
		mu.Unlock()
		if strings.Contains(script, "'simctl' 'list' 'devices'") {
			return listed, nil
		}
		return "", nil
	}
	return m, &commands, mu
}

func mustProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	return dir
}

func TestCheckoutClaimsReuseAndIsolation(t *testing.T) {
	listed := devicesJSON(
		Device{UDID: "SIM-001", Name: "iPhone 17 (blackburn slim 1)", State: "Booted", IsAvailable: true},
		Device{UDID: "SIM-002", Name: "iPhone 16 (blackburn full)", State: "Booted", IsAvailable: true},
	)
	projectA := mustProject(t)
	m, _, _ := manager(t, projectA, listed)
	first, err := m.Up(context.Background())
	if err != nil || first != "SIM-001" {
		t.Fatalf("first Up = %q, %v", first, err)
	}
	again, err := m.Up(context.Background())
	if err != nil || again != first {
		t.Fatalf("same checkout Up = %q, %v", again, err)
	}
	projectB := mustProject(t)
	m2 := *m
	m2.ProjectDir = projectB
	second, err := m2.Up(context.Background())
	if err != nil || second != "SIM-002" {
		t.Fatalf("other checkout Up = %q, %v", second, err)
	}
	if got, err := m.UDID(context.Background()); err != nil || got != first {
		t.Fatalf("UDID = %q, %v", got, err)
	}
}

func TestLegacyPoolNameAndBootPreference(t *testing.T) {
	t.Run("legacy name", func(t *testing.T) {
		m, _, _ := manager(t, mustProject(t), devicesJSON(Device{UDID: "SIM-A", Name: "iPhone 15 (blackburn sharp)", State: "Shutdown", IsAvailable: true}))
		got, err := m.Up(context.Background())
		if err != nil || got != "SIM-A" {
			t.Fatalf("Up = %q, %v", got, err)
		}
	})
	t.Run("hyphenated slim priority", func(t *testing.T) {
		m, _, _ := manager(t, mustProject(t), devicesJSON(
			Device{UDID: "SIM-FULL", Name: "iPhone (blackburn full)", State: "Shutdown", IsAvailable: true},
			Device{UDID: "SIM-SLIM", Name: "iPhone (blackburn slim-1)", State: "Shutdown", IsAvailable: true},
		))
		got, err := m.Up(context.Background())
		if err != nil || got != "SIM-SLIM" {
			t.Fatalf("Up = %q, %v", got, err)
		}
	})
	t.Run("booted slim before better rank shutdown", func(t *testing.T) {
		m, _, _ := manager(t, mustProject(t), devicesJSON(
			Device{UDID: "SIM-SHUTDOWN", Name: "iPhone (blackburn slim 1)", State: "Shutdown", IsAvailable: true},
			Device{UDID: "SIM-BOOTED", Name: "iPhone (blackburn slim 2)", State: "Booted", IsAvailable: true},
		))
		got, err := m.Up(context.Background())
		if err != nil || got != "SIM-BOOTED" {
			t.Fatalf("Up = %q, %v", got, err)
		}
	})
}

func TestSimProfileRanking(t *testing.T) {
	listed := devicesJSON(
		Device{UDID: "SIM-SLIM", Name: "iPhone (blackburn slim 1)", State: "Shutdown", IsAvailable: true},
		Device{UDID: "SIM-FULL", Name: "iPhone (blackburn full)", State: "Shutdown", IsAvailable: true},
	)
	for _, tc := range []struct {
		profile string
		want    string
	}{
		{profile: "dedicated", want: "SIM-FULL"},
		{profile: "full", want: "SIM-FULL"},
		{profile: "", want: "SIM-SLIM"},
		{profile: "slim-1x", want: "SIM-SLIM"},
		{profile: "other", want: "SIM-SLIM"},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			m, _, _ := manager(t, mustProject(t), listed)
			m.SimProfile = tc.profile
			got, err := m.Up(context.Background())
			if err != nil || got != tc.want {
				t.Fatalf("Up with profile %q = %q, %v; want %q", tc.profile, got, err, tc.want)
			}
		})
	}
}

func TestUpReleasesLockDuringBootAndStatusListing(t *testing.T) {
	listed := devicesJSON(
		Device{UDID: "SIM-001", Name: "iPhone 17 (blackburn slim 1)", State: "Shutdown", IsAvailable: true},
		Device{UDID: "SIM-002", Name: "iPhone 16 (blackburn slim 2)", State: "Shutdown", IsAvailable: true},
	)
	stateDir := filepath.Join(t.TempDir(), "state")
	first, _, _ := manager(t, mustProject(t), listed)
	second, _, _ := manager(t, mustProject(t), listed)
	first.StateDir, second.StateDir = stateDir, stateDir
	bootStarted := make(chan struct{}, 1)
	finishBoot := make(chan struct{})
	var finishOnce sync.Once
	finish := func() { finishOnce.Do(func() { close(finishBoot) }) }
	defer finish()
	first.Run = func(_ context.Context, args, _ []string) (string, error) {
		script := args[len(args)-1]
		if strings.Contains(script, "'simctl' 'list' 'devices'") {
			return listed, nil
		}
		if strings.Contains(script, "'bootstatus' 'SIM-001'") {
			select {
			case bootStarted <- struct{}{}:
			default:
			}
			<-finishBoot
		}
		return "", nil
	}
	firstUp := make(chan error, 1)
	go func() {
		_, err := first.Up(context.Background())
		firstUp <- err
	}()
	select {
	case <-bootStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("first Up did not reach blocked simctl bootstatus")
	}

	statusDone := make(chan error, 1)
	go func() {
		_, err := first.Status(context.Background())
		statusDone <- err
	}()
	secondUp := make(chan string, 1)
	secondErr := make(chan error, 1)
	go func() {
		udid, err := second.Up(context.Background())
		secondUp <- udid
		secondErr <- err
	}()
	select {
	case err := <-statusDone:
		if err != nil {
			t.Fatalf("Status while first boot was blocked: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Status waited for first project's blocked boot")
	}
	select {
	case udid := <-secondUp:
		if err := <-secondErr; err != nil || udid != "SIM-002" {
			t.Fatalf("second project's Up = %q, %v", udid, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second project's Up waited for first project's blocked boot")
	}
	finish()
	if err := <-firstUp; err != nil {
		t.Fatalf("first project's Up: %v", err)
	}
}

func TestUpBootFailureRemovesOnlyItsClaim(t *testing.T) {
	listed := devicesJSON(
		Device{UDID: "SIM-SLIM", Name: "iPhone (blackburn slim 1)", State: "Shutdown", IsAvailable: true},
		Device{UDID: "SIM-FULL", Name: "iPhone (blackburn full)", State: "Shutdown", IsAvailable: true},
	)
	projectA, projectB := mustProject(t), mustProject(t)
	m, _, _ := manager(t, projectA, listed)
	state, err := m.lock()
	if err != nil {
		t.Fatal(err)
	}
	if err := state.writeClaim(Claim{UDID: "SIM-FULL", Project: projectB, UpdatedAt: time.Now().UTC()}); err != nil {
		state.unlock()
		t.Fatal(err)
	}
	state.unlock()
	m.Run = func(_ context.Context, args, _ []string) (string, error) {
		script := args[len(args)-1]
		if strings.Contains(script, "'simctl' 'list' 'devices'") {
			return listed, nil
		}
		if strings.Contains(script, "'bootstatus' 'SIM-SLIM'") {
			return "", fmt.Errorf("boot failed")
		}
		return "", nil
	}
	if _, err := m.Up(context.Background()); err == nil || !strings.Contains(err.Error(), "boot failed") {
		t.Fatalf("Up error = %v, want boot failure", err)
	}
	state, err = m.lock()
	if err != nil {
		t.Fatal(err)
	}
	claims, err := state.claims(false)
	state.unlock()
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0].Project != projectB || claims[0].UDID != "SIM-FULL" {
		t.Fatalf("claims after failed boot = %#v, want only the other project's claim", claims)
	}
}

func TestFrontendPolicy(t *testing.T) {
	listed := devicesJSON(Device{UDID: "SIM-A", Name: "iPhone (blackburn full)", State: "Booted", IsAvailable: true})
	for _, keep := range []bool{true, false} {
		t.Run(fmt.Sprintf("keep=%t", keep), func(t *testing.T) {
			m, commands, mu := manager(t, mustProject(t), listed)
			m.KeepFrontend = keep
			if _, err := m.Up(context.Background()); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			joined := strings.Join(*commands, "\n")
			mu.Unlock()
			if keep && (strings.Contains(joined, "osascript") || strings.Contains(joined, "pkill")) {
				t.Fatalf("KeepFrontend touched Simulator.app: %s", joined)
			}
			if !keep && !strings.Contains(joined, "osascript") {
				t.Fatalf("headless Up did not quit Simulator.app: %s", joined)
			}
		})
	}
}

func TestInstallStagesBeforeInstall(t *testing.T) {
	m, commands, mu := manager(t, mustProject(t), "")
	m.DeviceHint = "SIM-001"
	app := filepath.Join(t.TempDir(), "My ' App.app")
	if err := os.Mkdir(app, 0755); err != nil {
		t.Fatal(err)
	}
	if err := m.Install(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := append([]string(nil), (*commands)...)
	mu.Unlock()
	if len(got) != 2 || !strings.HasPrefix(got[0], "rsync\x00") || !strings.Contains(got[1], "'simctl' 'install' 'SIM-001'") {
		t.Fatalf("unexpected install order/commands: %#v", got)
	}
	if !strings.Contains(got[1], `"$HOME/.blackburn/sim-apps/SIM-001/"`) || !strings.Contains(got[1], "'\"'\"'") {
		t.Fatalf("remote app path was not shell-safe: %s", got[1])
	}
}

func TestShotPreservesBinaryPNGBytes(t *testing.T) {
	data := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0xff, '\n'}
	m, _, _ := manager(t, mustProject(t), "")
	m.Run = nil
	m.DeviceHint = "SIM-A"
	m.RunBytes = func(_ context.Context, args, _ []string) ([]byte, error) {
		script := args[len(args)-1]
		if !strings.Contains(script, "'screenshot' '--type=png'") || !strings.Contains(script, "cat -- \"$tmp\"") {
			t.Fatalf("unexpected screenshot command %v", args)
		}
		return append([]byte(nil), data...), nil
	}
	out := filepath.Join(t.TempDir(), "nested", "shot.png")
	if err := m.Shot(context.Background(), out); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("screenshot bytes = %v, %v", got, err)
	}
	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0644 {
		t.Fatalf("screenshot mode = %v, %v", info.Mode(), err)
	}
	m.RunBytes = func(_ context.Context, _ []string, _ []string) ([]byte, error) {
		return []byte("Note: not a png\n"), nil
	}
	if err := m.Shot(context.Background(), out); err == nil || !strings.Contains(err.Error(), "invalid PNG") {
		t.Fatalf("expected invalid PNG error, got %v", err)
	}
}

func TestShotDefaultRunnerKeepsStderrOutOfPNG(t *testing.T) {
	bin := t.TempDir()
	ssh := filepath.Join(bin, "ssh")
	if err := os.WriteFile(ssh, []byte("#!/bin/sh\nprintf '\\211PNG\\r\\n\\032\\n\\000\\377'\nprintf 'warning on stderr\\n' >&2\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	m, _, _ := manager(t, mustProject(t), "")
	m.Run = nil
	m.DeviceHint = "SIM-A"
	out := filepath.Join(t.TempDir(), "shot.png")
	if err := m.Shot(context.Background(), out); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	want := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0xff}
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("stdout PNG = %v, %v", got, err)
	}
}

func TestDownWaitsForLastClaimAndHolder(t *testing.T) {
	listed := devicesJSON(Device{UDID: "SIM-A", Name: "iPhone (blackburn full)", State: "Booted", IsAvailable: true})
	t.Run("last checkout claim", func(t *testing.T) {
		projectA, projectB := mustProject(t), mustProject(t)
		m, commands, mu := manager(t, projectA, listed)
		m.DeviceHint = "SIM-A"
		m.KeepFrontend = false
		if _, err := m.Up(context.Background()); err != nil {
			t.Fatal(err)
		}
		state, err := m.lock()
		if err != nil {
			t.Fatal(err)
		}
		if err := state.writeClaim(Claim{UDID: "SIM-A", Project: projectB}); err != nil {
			state.unlock()
			t.Fatal(err)
		}
		state.unlock()
		if err := m.Down(context.Background()); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		joined := strings.Join(*commands, "\n")
		mu.Unlock()
		if strings.Contains(joined, "'shutdown'") {
			t.Fatalf("shutdown while a checkout claim remained: %s", joined)
		}
		m2 := *m
		m2.ProjectDir = projectB
		if err := m2.Down(context.Background()); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		joined = strings.Join(*commands, "\n")
		mu.Unlock()
		if !strings.Contains(joined, "'shutdown' 'SIM-A'") {
			t.Fatalf("last claim did not shutdown simulator: %s", joined)
		}
	})
	t.Run("holder", func(t *testing.T) {
		m, commands, mu := manager(t, mustProject(t), listed)
		m.DeviceHint = "SIM-A"
		m.KeepFrontend = false
		if _, err := m.Up(context.Background()); err != nil {
			t.Fatal(err)
		}
		release := m.RegisterHolder("SIM-A")
		if !m.HasClaims() {
			t.Fatal("holder was not registered")
		}
		if err := m.Down(context.Background()); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		joined := strings.Join(*commands, "\n")
		mu.Unlock()
		if strings.Contains(joined, "'shutdown'") {
			t.Fatalf("shutdown while holder remained: %s", joined)
		}
		release()
		if err := m.Down(context.Background()); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		joined = strings.Join(*commands, "\n")
		mu.Unlock()
		if !strings.Contains(joined, "'shutdown' 'SIM-A'") {
			t.Fatalf("released holder did not permit shutdown: %s", joined)
		}
	})
}

func TestAgentDeviceBootIDAndValidation(t *testing.T) {
	m, commands, mu := manager(t, mustProject(t), "")
	m.DeviceHint = "SIM-AB"
	if _, err := m.AgentDevice(context.Background(), "tap", `label="Save"`, "a; echo unsafe"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.BootID(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	joined := strings.Join(*commands, "\n")
	mu.Unlock()
	for _, want := range []string{"'--session' 'blackburn-SIM-AB'", "'--udid' 'SIM-AB'", `'a; echo unsafe'`} {
		if !strings.Contains(joined, want) {
			t.Fatalf("agent-device command missing %q: %s", want, joined)
		}
	}
	if !strings.Contains(joined, "'sysctl' '-n' 'kern.boottime'") {
		t.Fatalf("BootID command missing: %s", joined)
	}
	for _, ep := range []string{"", "-bad", "bad host", "host\nname", "host;touch"} {
		m.Endpoint.SSH = ep
		if _, err := m.BootID(context.Background()); err == nil {
			t.Errorf("accepted SSH endpoint %q", ep)
		}
	}
	m.Endpoint.SSH = "build-mac"
	m.DeviceHint = "bad/udid"
	if _, err := m.UDID(context.Background()); err == nil {
		t.Fatal("accepted invalid device hint")
	}
}

func TestConcurrentCheckoutAccess(t *testing.T) {
	var devices []Device
	for i := 0; i < 8; i++ {
		devices = append(devices, Device{UDID: fmt.Sprintf("SIM-%02d", i), Name: fmt.Sprintf("iPhone %d (blackburn slim)", i), State: "Booted", IsAvailable: true})
	}
	listed := devicesJSON(devices...)
	stateDir := filepath.Join(t.TempDir(), "state")
	projects := make([]string, 8)
	for i := range projects {
		projects[i] = filepath.Join(t.TempDir(), fmt.Sprintf("project-%d", i))
		if err := os.MkdirAll(projects[i], 0755); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	results := make(chan string, 16)
	for i := 0; i < 16; i++ {
		m, _, _ := manager(t, projects[i%8], listed)
		m.StateDir = stateDir
		wg.Add(1)
		go func() {
			defer wg.Done()
			udid, err := m.Up(context.Background())
			if err != nil {
				errs <- err
				return
			}
			results <- udid
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	close(results)
	seen := map[string]bool{}
	for udid := range results {
		seen[udid] = true
	}
	if len(seen) != 8 {
		t.Fatalf("concurrent leases got %d distinct simulators, want 8: %v", len(seen), seen)
	}
}

func TestPoolFallbackAndStatus(t *testing.T) {
	m, _, _ := manager(t, mustProject(t), devicesJSON(Device{UDID: "SIM-IP", Name: "iPhone 17 Pro", State: "Booted", IsAvailable: true}))
	got, err := m.Up(context.Background())
	if err != nil || got != "SIM-IP" {
		t.Fatalf("fallback Up = %q, %v", got, err)
	}
	status, err := m.Status(context.Background())
	if err != nil || status.LeasedUDID != got || len(status.BootedDevices) != 1 || !strings.Contains(status.String(), "1 booted device") {
		t.Fatalf("Status = %#v, %v", status, err)
	}
	noPhones, _, _ := manager(t, mustProject(t), devicesJSON(Device{UDID: "SIM-TV", Name: "Apple TV", State: "Booted", IsAvailable: true}))
	if _, err := noPhones.Up(context.Background()); err == nil || !strings.Contains(err.Error(), "create an iOS runtime") {
		t.Fatalf("expected actionable no-simulator error, got %v", err)
	}
}

func TestReleaseAllPolicyAndClearClaims(t *testing.T) {
	t.Run("remote frontend remains available", func(t *testing.T) {
		m, commands, mu := manager(t, mustProject(t), "")
		state, err := m.lock()
		if err != nil {
			t.Fatal(err)
		}
		if err := state.writeClaim(Claim{UDID: "SIM-A", Project: "/checkout"}); err != nil {
			state.unlock()
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(state.dir, "holders", "SIM-B."+fmt.Sprint(os.Getpid())), []byte("holder"), 0600); err != nil {
			state.unlock()
			t.Fatal(err)
		}
		state.unlock()
		if err := m.ReleaseAll(context.Background()); err != nil {
			t.Fatal(err)
		}
		if m.HasClaims() {
			t.Fatal("ReleaseAll left claims or holders")
		}
		mu.Lock()
		joined := strings.Join(*commands, "\n")
		mu.Unlock()
		if strings.Contains(joined, "'shutdown'") {
			t.Fatalf("remote KeepFrontend ReleaseAll shut down a simulator: %s", joined)
		}
	})
	t.Run("local VM shuts down without quitting frontend", func(t *testing.T) {
		m, commands, mu := manager(t, mustProject(t), "")
		m.Endpoint = config.Endpoint{Provider: "blackburn", SSH: "local-vm"}
		state, err := m.lock()
		if err != nil {
			t.Fatal(err)
		}
		if err := state.writeClaim(Claim{UDID: "SIM-A", Project: "/checkout"}); err != nil {
			state.unlock()
			t.Fatal(err)
		}
		state.unlock()
		if err := m.ReleaseAll(context.Background()); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		joined := strings.Join(*commands, "\n")
		mu.Unlock()
		if !strings.Contains(joined, "'shutdown' 'SIM-A'") || strings.Contains(joined, "osascript") || strings.Contains(joined, "pkill") {
			t.Fatalf("local ReleaseAll policy was not respected: %s", joined)
		}
	})
}

func TestControlMasterArgsUseShortEndpointSpecificSocket(t *testing.T) {
	shortState, err := os.MkdirTemp("", "sp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortState) })
	m, _, _ := manager(t, mustProject(t), "")
	env := []string{"HOME=" + t.TempDir(), "BLACKBURN_SIM_STATE_DIR=" + shortState}
	ep := m.Endpoint
	m.StateDir, m.Env = shortState, env
	args := ControlArgs(ep, shortState, env)
	wantArgs := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "ControlMaster=auto", "-o", "ControlPersist=300"}
	if strings.Join(args[:8], "\x00") != strings.Join(wantArgs, "\x00") || !strings.HasPrefix(args[9], "ControlPath=") {
		t.Fatalf("ControlArgs = %v", args)
	}
	joined := strings.Join(append([]string{"ssh", "-T"}, args...), " ")
	sock := ControlPath(ep, shortState, env)
	dir := filepath.Dir(sock)
	if !strings.Contains(joined, "ControlMaster=auto") || !strings.Contains(joined, "ControlPersist=300") || dir == "/tmp" || !strings.HasPrefix(sock, shortState+string(filepath.Separator)) {
		t.Fatalf("missing or insecure SSH control master configuration: args=%v sock=%s", args, sock)
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatalf("control socket directory permissions invalid: info=%v err=%v", info, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Getuid() {
		t.Fatalf("control socket directory owner = %v, want uid %d", info.Sys(), os.Getuid())
	}
	if len(sock) > 100 {
		t.Fatalf("control socket path too long: %s", sock)
	}
	if got := m.controlPath(); got != sock {
		t.Fatalf("Manager.controlPath = %q, want shared ControlPath %q", got, sock)
	}
	if !strings.Contains(strings.Join(m.ssh("true"), " "), "ControlPath="+sock) {
		t.Fatal("Manager.ssh did not use shared ControlArgs")
	}
}

func TestStateDirUsesManagerEnv(t *testing.T) {
	base := t.TempDir()
	m := Manager{
		Endpoint: config.Endpoint{Provider: "blackburn", SSH: "blackburn"},
		Env:      []string{"HOME=" + filepath.Join(base, "home"), "XDG_STATE_HOME=" + filepath.Join(base, "xdg")},
	}
	got := m.stateDir()
	if !strings.HasPrefix(got, filepath.Join(base, "xdg", "blackburn", "sim")) {
		t.Fatalf("expected XDG_STATE_HOME from Manager.Env, got %s", got)
	}
	explicit := filepath.Join(base, "explicit")
	m.Env = append(m.Env, "BLACKBURN_SIM_STATE_DIR="+explicit)
	if got := m.stateDir(); got != explicit {
		t.Fatalf("expected BLACKBURN_SIM_STATE_DIR override %s, got %s", explicit, got)
	}
}
