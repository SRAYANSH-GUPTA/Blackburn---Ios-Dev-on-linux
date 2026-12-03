package vm

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"blackburn/internal/config"
	"github.com/pelletier/go-toml/v2"
)

func seedLegacyNested(t *testing.T, home string, nested bool) (string, string, []byte) {
	t.Helper()
	legacy := filepath.Join(home, ".local", "share", "macbox")
	vmDir := filepath.Join(legacy, "vms", "mac")
	if nested {
		vmDir = filepath.Join(legacy, "home", ".local", "share", "reims-ctl", "vms", "mac")
		if err := os.MkdirAll(filepath.Join(legacy, "home", ".config", "reims-ctl"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(legacy, "selkies-venv"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(legacy, "selkies-venv", "keep"), []byte("unrelated"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(vmDir, 0700); err != nil {
		t.Fatal(err)
	}
	original := []byte(`name = "mac"
cpus = 8
memory_mib = 8192
disk = "disk.qcow2"
video_acceleration = false
extra_args = ["-netdev", "{\"type\":\"passt\",\"id\":\"net0\",\"tcp-ports\":[{\"str\":\"22\"}],\"ipv6\":false}", "-device", "virtio-net-pci,netdev=net0,id=net0,addr=0x3", "-set", "drive.disk.cache=writeback"]
[display]
resolution = "1920x1080"
hidpi = false
refresh = 60
[network]
enabled = false
[extra_env]
SDL_VIDEO_DRIVER = "wayland"
WAYLAND_DISPLAY = "/tmp/host-wayland/wayland-0"
XDG_RUNTIME_DIR = "/tmp/xdg"
KEEP = "yes"
`)
	if err := os.WriteFile(filepath.Join(vmDir, "vm.toml"), original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vmDir, "disk.qcow2"), []byte("disk-bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte("Host macbox\n  Port 2255\n  User maac\n\nHost other\n  User dev\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"macbox_ed25519": "private", "macbox_ed25519.pub": "public", "known_hosts_macbox": "known host"} {
		if err := os.WriteFile(filepath.Join(sshDir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return legacy, vmDir, original
}

func stoppedLegacyRunner(t *testing.T, wantNested bool, output string) Runner {
	t.Helper()
	return func(_ context.Context, args, env []string) (string, error) {
		if len(args) >= 3 && args[0] == "reims-ctl" && args[1] == "list" && args[2] == "--json" {
			dataEnv := lastEnv(env, "REIMS_CTL_DATA_DIR")
			cfgEnv := lastEnv(env, "REIMS_CTL_CONFIG_DIR")
			if wantNested {
				if !strings.HasSuffix(dataEnv, "home/.local/share/reims-ctl") || !strings.HasSuffix(cfgEnv, "home/.config/reims-ctl") {
					t.Errorf("nested legacy listing used wrong paths: data=%q cfg=%q", dataEnv, cfgEnv)
				}
			} else if dataEnv == "" || !strings.HasSuffix(cfgEnv, ".config/macbox") {
				t.Errorf("legacy listing used wrong paths: data=%q cfg=%q", dataEnv, cfgEnv)
			}
			return output, nil
		}
		return "", nil
	}
}

func TestMigrateMovesNestedAndFlatVMsSanitizesAndPreservesUnrelatedFiles(t *testing.T) {
	for _, nested := range []bool{true, false} {
		name := "flat"
		if nested {
			name = "nested"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			legacy, vmSrcDir, original := seedLegacyNested(t, home, nested)
			result, err := Migrate(context.Background(), MigrateOptions{Home: home, Run: stoppedLegacyRunner(t, nested, `[]`)})
			if err != nil {
				t.Fatal(err)
			}
			destination := filepath.Join(home, ".local", "share", "blackburn")
			if result.Destination != destination || len(result.VMs) != 1 || result.VMs[0] != "mac" {
				t.Fatalf("migration result: %+v", result)
			}
			if _, err := os.Stat(vmSrcDir); !os.IsNotExist(err) {
				t.Fatalf("legacy VM dir remains: %v", err)
			}
			if nested {
				if b, err := os.ReadFile(filepath.Join(legacy, "selkies-venv", "keep")); err != nil || string(b) != "unrelated" {
					t.Fatalf("unrelated legacy file touched: %v", err)
				}
			}
			vmPath := filepath.Join(destination, "reims", "vms", "mac", "vm.toml")
			b, err := os.ReadFile(vmPath)
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err = toml.Unmarshal(b, &doc); err != nil {
				t.Fatal(err)
			}
			if _, ok := doc["video_acceleration"]; ok {
				t.Fatal("obsolete video_acceleration survived")
			}
			display := doc["display"].(map[string]any)
			if _, ok := display["hidpi"]; ok {
				t.Fatal("obsolete hidpi survived")
			}
			if _, ok := display["refresh"]; ok {
				t.Fatal("obsolete refresh survived")
			}
			args := doc["extra_args"].([]any)
			if len(args) != 2 || args[0] != "-set" || args[1] != "drive.disk.cache=writeback" {
				t.Fatalf("passt arguments not converted: %#v", args)
			}
			network := doc["network"].(map[string]any)
			if network["enabled"] != true || network["ssh_port"] != int64(2255) {
				t.Fatalf("network conversion: %#v", network)
			}
			extra := doc["extra_env"].(map[string]any)
			if extra["KEEP"] != "yes" || extra["REIMS_VGPU_VIEW_STATE"] != filepath.Join(destination, "run", "mac", "view-state") {
				t.Fatalf("environment migration: %#v", extra)
			}
			for _, removed := range []string{"SDL_VIDEO_DRIVER", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR"} {
				if _, ok := extra[removed]; ok {
					t.Errorf("container-only environment %s survived", removed)
				}
			}
			backup, err := os.ReadFile(vmPath + ".pre-migrate")
			if err != nil || string(backup) != string(original) {
				t.Fatalf("original VM config backup=%q err=%v", backup, err)
			}
			registryPath := filepath.Join(home, ".config", "blackburn", "reims", "vms.toml")
			registry, err := os.ReadFile(registryPath)
			if err != nil {
				t.Fatal(err)
			}
			var registryDoc map[string]any
			if err = toml.Unmarshal(registry, &registryDoc); err != nil {
				t.Fatal(err)
			}
			entries, ok := registryDoc["vm"].([]any)
			if !ok || len(entries) != 1 {
				t.Fatalf("registry entries: %#v", registryDoc)
			}
			entry := entries[0].(map[string]any)
			wantVMDir := filepath.Join(destination, "reims", "vms", "mac")
			if entry["name"] != "mac" || entry["dir"] != wantVMDir {
				t.Fatalf("registry entry=%#v want dir=%s", entry, wantVMDir)
			}
			cfg, err := config.Load(filepath.Join(home, ".config", "blackburn", "config.toml"))
			if err != nil || cfg.Endpoints["local"].Provider != "blackburn" || cfg.Endpoints["local"].SSH != "blackburn" {
				t.Fatalf("config update: %+v %v", cfg.Endpoints["local"], err)
			}
			ssh := filepath.Join(home, ".ssh")
			for name, want := range map[string]string{"blackburn_ed25519": "private", "blackburn_ed25519.pub": "public", "known_hosts_blackburn": "known host"} {
				got, err := os.ReadFile(filepath.Join(ssh, name))
				if err != nil || string(got) != want {
					t.Errorf("copied %s=%q err=%v", name, got, err)
				}
			}
			sshConfig, err := os.ReadFile(filepath.Join(ssh, "config"))
			if err != nil || !strings.Contains(string(sshConfig), "Host other\n  User dev") || !strings.Contains(string(sshConfig), "Host blackburn\n  HostName 127.0.0.1\n  Port 2255\n  User maac") {
				t.Fatalf("SSH host config=%q err=%v", sshConfig, err)
			}
			for name, want := range map[string]string{"macbox_ed25519": "private", "macbox_ed25519.pub": "public", "known_hosts_macbox": "known host"} {
				got, err := os.ReadFile(filepath.Join(ssh, name))
				if err != nil || string(got) != want {
					t.Errorf("legacy credential %s changed: %q err=%v", name, got, err)
				}
			}
		})
	}
}

func TestMigrateDryRunAndRunningRefusalDoNotMutateLegacy(t *testing.T) {
	for _, state := range []string{"running", "paused"} {
		t.Run(state, func(t *testing.T) {
			home := t.TempDir()
			_, vmDir, original := seedLegacyNested(t, home, true)
			_, err := Migrate(context.Background(), MigrateOptions{Home: home, Run: stoppedLegacyRunner(t, true, `[{"name":"mac","state":"`+state+`"}]`)})
			if err == nil || !strings.Contains(err.Error(), state) {
				t.Fatalf("%s VM was not refused: %v", state, err)
			}
			got, readErr := os.ReadFile(filepath.Join(vmDir, "vm.toml"))
			if readErr != nil || string(got) != string(original) {
				t.Fatalf("refusal changed source: %v", readErr)
			}
		})
	}
	home := t.TempDir()
	_, vmDir, original := seedLegacyNested(t, home, true)
	result, err := Migrate(context.Background(), MigrateOptions{Home: home, DryRun: true, Run: stoppedLegacyRunner(t, true, `[]`)})
	if err != nil || !result.DryRun || len(result.Actions) == 0 || len(result.VMs) != 1 || result.VMs[0] != "mac" {
		t.Fatalf("dry run=%+v err=%v", result, err)
	}
	if _, err := os.Stat(result.Destination); !os.IsNotExist(err) {
		t.Fatalf("dry run created destination: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(vmDir, "vm.toml"))
	if err != nil || string(got) != string(original) {
		t.Fatalf("dry run changed source: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "blackburn")); !os.IsNotExist(err) {
		t.Fatalf("dry run created config: %v", err)
	}
}

func TestMigrateCopyForceAndDestinationBackup(t *testing.T) {
	home := t.TempDir()
	_, vmDir, _ := seedLegacyNested(t, home, true)
	destination := filepath.Join(home, ".local", "share", "blackburn")
	existingVM := filepath.Join(destination, "reims", "vms", "mac")
	if err := os.MkdirAll(existingVM, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existingVM, "existing"), []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Migrate(context.Background(), MigrateOptions{Home: home, Copy: true, Run: stoppedLegacyRunner(t, true, `[]`)})
	if err == nil || !strings.Contains(err.Error(), "destination exists") {
		t.Fatalf("existing destination was overwritten: %v", err)
	}
	result, err := Migrate(context.Background(), MigrateOptions{Home: home, Copy: true, Force: true, Run: stoppedLegacyRunner(t, true, `[]`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(vmDir); err != nil {
		t.Fatalf("copy mode removed source: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(existingVM, "vm.toml")); err != nil || len(b) == 0 {
		t.Fatalf("copy mode missing migrated VM: %v", err)
	}
	backup := existingVM + ".pre-migrate"
	if b, err := os.ReadFile(filepath.Join(backup, "existing")); err != nil || string(b) != "keep me" {
		t.Fatalf("forced destination backup=%q err=%v", b, err)
	}
	if result.Destination != destination {
		t.Fatalf("destination=%s", result.Destination)
	}
}

func TestMigrateRollbackRestoresOriginalTreeAndConfigOnSSHConflict(t *testing.T) {
	home := t.TempDir()
	_, vmDir, original := seedLegacyNested(t, home, true)
	ssh := filepath.Join(home, ".ssh")
	if err := os.WriteFile(filepath.Join(ssh, "blackburn_ed25519"), []byte("existing target key"), 0600); err != nil {
		t.Fatal(err)
	}
	sshConfigBefore, err := os.ReadFile(filepath.Join(ssh, "config"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Migrate(context.Background(), MigrateOptions{Home: home, Run: stoppedLegacyRunner(t, true, `[]`)})
	if err == nil || !strings.Contains(err.Error(), "SSH destination exists") {
		t.Fatalf("expected SSH conflict, got %v", err)
	}
	if b, readErr := os.ReadFile(filepath.Join(vmDir, "vm.toml")); readErr != nil || string(b) != string(original) {
		t.Fatalf("rollback did not restore original VM config: %v", readErr)
	}
	if _, err := os.Stat(filepath.Join(vmDir, "vm.toml.pre-migrate")); !os.IsNotExist(err) {
		t.Fatalf("rollback left temporary backup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "share", "blackburn", "reims", "vms", "mac")); !os.IsNotExist(err) {
		t.Fatalf("rollback left migrated VM: %v", err)
	}
	for _, path := range []string{filepath.Join(home, ".config", "blackburn", "config.toml"), filepath.Join(home, ".config", "blackburn", "reims", "vms.toml")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("rollback left config %s: %v", path, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(ssh, "blackburn_ed25519")); string(b) != "existing target key" {
		t.Fatalf("rollback changed existing key: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(ssh, "config")); string(b) != string(sshConfigBefore) {
		t.Fatalf("rollback changed SSH config: %q", b)
	}
}

func TestSparseMigrationCopyPreservesFileContents(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "sparse")
	dst := filepath.Join(root, "copy", "sparse")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteAt([]byte("start"), 0); err == nil {
		_, err = f.WriteAt([]byte("end"), 4*1024*1024)
	}
	if err == nil {
		err = f.Close()
	} else {
		_ = f.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = copySparseFile(src, dst, 0600); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(src)
	b, _ := os.ReadFile(dst)
	if string(a) != string(b) {
		t.Fatal("sparse copy content differs")
	}
}

func TestLegacyRunningProbeAcceptsStoppedJSON(t *testing.T) {
	home := t.TempDir()
	legacy := filepath.Join(home, ".local", "share", "macbox")
	_, vmDir, _ := seedLegacyNested(t, home, true)
	vms := []legacyVM{{name: "mac", srcDir: vmDir}}
	output, _ := json.Marshal([]map[string]string{{"name": "mac", "state": "stopped"}})
	if err := legacyStopped(context.Background(), legacy, home, vms, stoppedLegacyRunner(t, true, string(output))); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyStoppedFailsClosedOnErrorsMalformedOrActiveQMP(t *testing.T) {
	t.Run("malformed json", func(t *testing.T) {
		home := t.TempDir()
		legacy, vmDir, _ := seedLegacyNested(t, home, true)
		err := legacyStopped(context.Background(), legacy, home, []legacyVM{{name: "mac", srcDir: vmDir}}, stoppedLegacyRunner(t, true, `{bad`))
		if err == nil || !strings.Contains(err.Error(), "malformed JSON") {
			t.Fatalf("expected malformed JSON error, got %v", err)
		}
	})
	t.Run("unknown state", func(t *testing.T) {
		home := t.TempDir()
		legacy, vmDir, _ := seedLegacyNested(t, home, true)
		err := legacyStopped(context.Background(), legacy, home, []legacyVM{{name: "mac", srcDir: vmDir}}, stoppedLegacyRunner(t, true, `[{"name":"mac","state":"suspending"}]`))
		if err == nil || !strings.Contains(err.Error(), "suspending") {
			t.Fatalf("expected unknown state refusal, got %v", err)
		}
	})
	t.Run("probe execution error", func(t *testing.T) {
		home := t.TempDir()
		legacy, vmDir, _ := seedLegacyNested(t, home, true)
		err := legacyStopped(context.Background(), legacy, home, []legacyVM{{name: "mac", srcDir: vmDir}}, func(context.Context, []string, []string) (string, error) {
			return "", errors.New("permission denied")
		})
		if err == nil || !strings.Contains(err.Error(), "probe failed") {
			t.Fatalf("expected probe failure, got %v", err)
		}
	})
	t.Run("malformed qemu.pid with missing reims-ctl", func(t *testing.T) {
		home := t.TempDir()
		legacy, vmDir, _ := seedLegacyNested(t, home, false)
		if err := os.WriteFile(filepath.Join(vmDir, "qemu.pid"), []byte("not-a-pid\n"), 0600); err != nil {
			t.Fatal(err)
		}
		err := legacyStopped(context.Background(), legacy, home, []legacyVM{{name: "mac", srcDir: vmDir}}, func(context.Context, []string, []string) (string, error) {
			return "", exec.ErrNotFound
		})
		if err == nil || !strings.Contains(err.Error(), "malformed legacy QEMU PID") {
			t.Fatalf("expected malformed PID failure, got %v", err)
		}
	})
	t.Run("active qmp socket", func(t *testing.T) {
		home, err := os.MkdirTemp("", "mig-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(home) })
		legacy, vmDir, _ := seedLegacyNested(t, home, false)
		sock := filepath.Join(vmDir, "mac.qmp")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		err = legacyStopped(context.Background(), legacy, home, []legacyVM{{name: "mac", srcDir: vmDir}}, func(context.Context, []string, []string) (string, error) {
			return "", exec.ErrNotFound
		})
		if err == nil || !strings.Contains(err.Error(), "active") {
			t.Fatalf("expected active QMP refusal, got %v", err)
		}
	})
}

func TestMigrateHonorsCustomConfigAndForceRefusesSSHOverwrite(t *testing.T) {
	home := t.TempDir()
	seedLegacyNested(t, home, true)
	customXDG := filepath.Join(t.TempDir(), "xdg-cfg")
	customConfig := filepath.Join(t.TempDir(), "custom", "blackburn.toml")
	result, err := Migrate(context.Background(), MigrateOptions{
		Home:       home,
		ConfigPath: customConfig,
		Env:        []string{"XDG_CONFIG_HOME=" + customXDG},
		Copy:       true,
		Run:        stoppedLegacyRunner(t, true, `[]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "blackburn", "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("default config created despite ConfigPath override: %v", err)
	}
	if _, err := os.Stat(filepath.Join(customXDG, "blackburn", "reims", "vms.toml")); err != nil {
		t.Fatalf("custom XDG_CONFIG_HOME registry missing: %v", err)
	}
	cfg, err := config.Load(customConfig)
	if err != nil || cfg.Endpoints["local"].Provider != "blackburn" || result.VMs[0] != "mac" {
		t.Fatalf("custom config update failed: cfg=%+v err=%v", cfg, err)
	}
	_, err = Migrate(context.Background(), MigrateOptions{
		Home:       home,
		ConfigPath: customConfig,
		Env:        []string{"XDG_CONFIG_HOME=" + customXDG},
		Force:      true,
		Copy:       true,
		Run:        stoppedLegacyRunner(t, true, `[]`),
	})
	if err == nil || !strings.Contains(err.Error(), "SSH destination exists") {
		t.Fatalf("expected SSH destination conflict even with Force, got %v", err)
	}
}
