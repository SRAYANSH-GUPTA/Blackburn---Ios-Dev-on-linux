package vm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackburn/internal/config"
)

func TestCreateGPUsAndNext(t *testing.T) {
	p := testPaths(t)
	var call []string
	run := func(_ context.Context, args, _ []string) (string, error) {
		call = append([]string(nil), args...)
		if hasArg(args, "gpus") {
			return "Intel Arc\n\nNVIDIA RTX\n", nil
		}
		return "created", nil
	}
	cfg := config.Defaults()
	if err := Create(context.Background(), p, CreateOptions{Profile: cfg.Profiles["studio"], Config: cfg}, run); err != nil {
		t.Fatal(err)
	}
	if !hasArg(call, "create") || !hasArg(call, p.VMName) || !hasArg(call, "--ssh-port") || !hasArg(call, "2226") {
		t.Fatalf("create args: %v", call)
	}
	gpus, err := GPUs(context.Background(), p, run)
	if err != nil || len(gpus) != 2 || gpus[0] != "Intel Arc" || gpus[1] != "NVIDIA RTX" {
		t.Fatalf("GPUs=%v err=%v", gpus, err)
	}
	if Next(nil) != "mac" || Next([]string{"mac", "mac-2", "other"}) != "mac-3" {
		t.Fatal("Next did not select an unused VM name")
	}
}

func TestSSHBootstrapIsIdempotentAndPreservesOtherHosts(t *testing.T) {
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(sshDir, "config")
	if err := os.WriteFile(configPath, []byte("Host work\n  User dev\n\nHost blackburn oldalias\n  Port 9999\n  User old\n"), 0600); err != nil {
		t.Fatal(err)
	}
	keyCalls := 0
	run := func(_ context.Context, args, _ []string) (string, error) {
		keyCalls++
		if len(args) > 0 && args[0] == "ssh-keygen" {
			at := 0
			for i := range args {
				if args[i] == "-f" {
					at = i + 1
				}
			}
			if at == 0 {
				t.Fatal("ssh-keygen omitted private key path")
			}
			if err := os.WriteFile(args[at], []byte("private"), 0600); err != nil {
				return "", err
			}
			if err := os.WriteFile(args[at]+".pub", []byte("public"), 0600); err != nil {
				return "", err
			}
		}
		return "", nil
	}
	if err := SSHBootstrap(home, run); err != nil {
		t.Fatal(err)
	}
	if err := SSHBootstrap(home, run); err != nil {
		t.Fatal(err)
	}
	if keyCalls != 1 {
		t.Fatalf("ssh-keygen called %d times", keyCalls)
	}
	b, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if strings.Count(text, "Host blackburn") != 1 || !strings.Contains(text, "Host work\n  User dev") || !strings.Contains(text, "Port 2226") || !strings.Contains(text, "User maac") || !strings.Contains(text, "UserKnownHostsFile ~/.ssh/known_hosts_blackburn") || strings.Contains(text, "Port 9999") {
		t.Fatalf("SSH config not safely replaced:\n%s", text)
	}
	for _, name := range []string{"blackburn_ed25519", "blackburn_ed25519.pub", "known_hosts_blackburn"} {
		if _, err := os.Stat(filepath.Join(sshDir, name)); err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}
}
