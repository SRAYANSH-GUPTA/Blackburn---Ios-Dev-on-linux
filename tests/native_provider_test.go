package tests

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"blackburn/internal/cli"
	"blackburn/internal/config"
	"blackburn/internal/hardware"
)

func nativeApp(t *testing.T) (*cli.App, *[][]string) {
	t.Helper()
	root := t.TempDir()
	a := cli.New(root)
	a.Root = root
	a.ConfigPath = filepath.Join(root, "config.toml")
	a.StateDir = filepath.Join(root, "state")
	a.Env = []string{"HOME=" + root, "BLACKBURN_ENV=" + filepath.Join(root, "missing-env"), "BLACKBURN_DATA_DIR=" + filepath.Join(root, "data"), "BLACKBURN_SIM_STATE_DIR=" + filepath.Join(root, "sim-state"), "PATH=/usr/bin:/bin"}
	a.Timeout = time.Second
	a.AvailableMiB = func() int64 { return 32 * 1024 }
	a.ProbeHardware = func() (hardware.Report, error) { return hardware.Report{}, nil }
	if err := config.Save(a.ConfigPath, config.Defaults()); err != nil {
		t.Fatal(err)
	}
	paths := filepath.Join(root, "data", "reims", "vms", "mac")
	if err := os.MkdirAll(paths, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths, "vm.toml"), []byte("name='mac'\ndisk='disk.qcow2'\ncpus=4\nmemory_mib=5120\n[display]\nresolution='640x480'\n[extra_env]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := [][]string{}
	running := false
	devices := `{"devices":{"runtime":[{"udid":"SIM-1","name":"iPhone pool (blackburn slim 1)","state":"Booted","isAvailable":true}]}}`
	a.Run = func(_ context.Context, args, _ []string) (string, error) {
		calls = append(calls, append([]string(nil), args...))
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "reims-ctl list"):
			if running {
				return "mac running\n", nil
			}
			return "mac stopped\n", nil
		case strings.Contains(joined, "reims-ctl start mac"):
			running = true
			return "", nil
		case strings.Contains(joined, "xcrun --find simctl"):
			return "/Applications/Xcode.app/Contents/Developer/usr/bin/simctl\n", nil
		case strings.Contains(joined, "sysctl -n kern.boottime"):
			return "boot-time\n/Library/GPUBundles/reims-graphics.bundle:gpu-id\n", nil
		case strings.Contains(joined, "blackburn-guest"):
			return "prewarm-ready\n", nil
		case strings.Contains(joined, "'devices' 'available' '-j'"):
			return devices, nil
		case strings.Contains(joined, "simctl' 'launch"):
			return "org.example.app: launched\n", nil
		default:
			return "", nil
		}
	}
	return a, &calls
}

func TestNativeVMCLIAndSimulatorFlow(t *testing.T) {
	a, calls := nativeApp(t)
	if exit := a.Main([]string{"up"}); exit != 0 {
		t.Fatalf("up failed: exit %d: %v", exit, a.Err)
	}
	if exit := a.Main([]string{"sim", "up"}); exit != 0 {
		t.Fatalf("sim up failed: exit %d: %v", exit, a.Err)
	}
	if exit := a.Main([]string{"sim", "run", "org.example.app"}); exit != 0 {
		t.Fatalf("sim run failed: exit %d: %v", exit, a.Err)
	}
	var sawStart, sawPoolList, sawLaunch bool
	for _, call := range *calls {
		joined := strings.Join(call, " ")
		sawStart = sawStart || strings.Contains(joined, "reims-ctl start mac --headless")
		sawPoolList = sawPoolList || strings.Contains(joined, "'xcrun' 'simctl' 'list' 'devices' 'available' '-j'")
		sawLaunch = sawLaunch || strings.Contains(joined, "simctl launch 'SIM-1' 'org.example.app'")
	}
	if !sawStart || !sawPoolList || !sawLaunch {
		t.Fatalf("native engine/pool integration missing: start=%v list=%v launch=%v calls=%v", sawStart, sawPoolList, sawLaunch, *calls)
	}
}

func TestNativeVMCreateCommand(t *testing.T) {
	a, calls := nativeApp(t)
	if exit := a.Main([]string{"vm", "create", "--name=work", "--disk=32G"}); exit != 0 {
		t.Fatalf("vm create failed: exit %d: %v", exit, a.Err)
	}
	for _, call := range *calls {
		joined := strings.Join(call, " ")
		if strings.Contains(joined, "reims-ctl create work --cpus 4 --memory 5120M") && strings.Contains(joined, "--disk-size 32G") {
			return
		}
	}
	t.Fatalf("native VM create was not invoked: %v", *calls)
}
