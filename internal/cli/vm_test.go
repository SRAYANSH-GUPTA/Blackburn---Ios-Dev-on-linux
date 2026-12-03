package cli

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackburn/internal/config"
)

func TestVMReadCommandsAndQMPStatus(t *testing.T) {
	a, out, calls := testApp(t)
	run := a.Run
	a.Run = func(ctx context.Context, args, env []string) (string, error) {
		if strings.HasSuffix(strings.Join(args, " "), "reims-ctl gpus") {
			*calls = append(*calls, args)
			return "Intel ANV\nNVIDIA Vulkan\n", nil
		}
		return run(ctx, args, env)
	}
	if exit := a.Main([]string{"vm", "gpus"}); exit != 0 || out.String() != "Intel ANV\nNVIDIA Vulkan\n" {
		t.Fatalf("vm gpus: exit=%d out=%q err=%v", exit, out.String(), a.Err)
	}
	out.Reset()
	if exit := a.Main([]string{"vm", "next"}); exit != 0 || !strings.Contains(out.String(), "blackburn vm create --name=mac-2") {
		t.Fatalf("vm next: exit=%d out=%q err=%v", exit, out.String(), a.Err)
	}
	paths := a.vmPaths(config.Defaults())
	if err := os.MkdirAll(paths.RunDir, 0700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(paths.RunDir, paths.VMName+".qmp")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		if _, err = fmt.Fprintln(conn, `{"QMP":{}}`); err != nil {
			serverErr <- err
			return
		}
		reader := bufio.NewReader(conn)
		for i, expected := range []string{"qmp_capabilities", "query-status"} {
			line, readErr := reader.ReadString('\n')
			if readErr != nil {
				serverErr <- readErr
				return
			}
			if !strings.Contains(line, expected) {
				serverErr <- fmt.Errorf("unexpected QMP request: %s", line)
				return
			}
			response := `{"return":{},"id":1}`
			if i == 1 {
				response = `{"return":{"status":"running"},"id":2}`
			}
			if _, err = fmt.Fprintln(conn, response); err != nil {
				serverErr <- err
				return
			}
		}
		serverErr <- nil
	}()
	out.Reset()
	if exit := a.Main([]string{"vm", "qmp", "status"}); exit != 0 || !strings.Contains(out.String(), `"status":"running"`) {
		t.Fatalf("vm qmp status: exit=%d out=%q err=%v", exit, out.String(), a.Err)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestVMMigrateDryRunIsReadOnly(t *testing.T) {
	a, out, _ := testApp(t)
	source := filepath.Join(a.Root, "legacy")
	vmDir := filepath.Join(source, "vms", "work")
	if err := os.MkdirAll(vmDir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"vm.toml": "name='work'\n", "disk.qcow2": "fixture"} {
		if err := os.WriteFile(filepath.Join(vmDir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	destination := filepath.Join(a.Root, "destination")
	a.Run = func(_ context.Context, args, _ []string) (string, error) {
		if len(args) > 1 && args[1] == "list" {
			return `[]`, nil
		}
		return "", nil
	}
	if exit := a.Main([]string{"vm", "migrate", "--source=" + source, "--destination=" + destination, "--dry-run"}); exit != 0 {
		t.Fatalf("vm migrate: exit=%d out=%s err=%v", exit, out.String(), a.Err)
	}
	if _, err := os.Stat(filepath.Join(vmDir, "disk.qcow2")); err != nil {
		t.Fatal("dry-run changed source", err)
	}
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatalf("dry-run created destination: %v", err)
	}
}

func TestVMMutationsAcquireOperationLock(t *testing.T) {
	a, _, _ := testApp(t)
	source := filepath.Join(a.Root, "legacy")
	vmDir := filepath.Join(source, "vms", "work")
	if err := os.MkdirAll(vmDir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"vm.toml": "name='work'\n", "disk.qcow2": "fixture"} {
		if err := os.WriteFile(filepath.Join(vmDir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a.Run = func(_ context.Context, args, _ []string) (string, error) {
		if len(args) > 1 && args[1] == "list" {
			return `[]`, nil
		}
		return "", nil
	}
	unlock, err := a.lockOp("other")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if exit := a.Main([]string{"vm", "create", "--name=work"}); exit != 4 {
		t.Fatalf("expected busy lock exit 4 for vm create, got %d (%v)", exit, a.Err)
	}
	if exit := a.Main([]string{"vm", "migrate", "--source=" + source}); exit != 4 {
		t.Fatalf("expected busy lock exit 4 for vm migrate, got %d (%v)", exit, a.Err)
	}
	if exit := a.Main([]string{"vm", "migrate", "--source=" + source, "--dry-run"}); exit != 0 {
		t.Fatalf("expected dry-run to bypass busy lock, got %d (%v)", exit, a.Err)
	}
}
