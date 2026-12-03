package vm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"blackburn/internal/config"
)

type CreateOptions struct {
	Profile  config.Profile
	Config   config.Config
	DiskSize string
	Start    bool
}

func Create(ctx context.Context, p Paths, opts CreateOptions, run Runner) error {
	name := p.VMName
	if !validVMName(name) {
		return fmt.Errorf("invalid VM name %q", name)
	}
	args := []string{ctlPath(p), "create", name, "--cpus", strconv.Itoa(opts.Profile.CPUs), "--memory", strconv.Itoa(opts.Profile.Memory) + "M", "--resolution", opts.Profile.Display, "--network", "true", "--ssh-port", "2226"}
	if opts.DiskSize != "" {
		args = append(args, "--disk-size", opts.DiskSize)
	}
	if opts.Start {
		args = append(args, "--start")
	}
	_, err := execute(ctx, run, args, ctlEnv(p))
	return err
}

func GPUs(ctx context.Context, p Paths, run Runner) ([]string, error) {
	out, err := execute(ctx, run, []string{ctlPath(p), "gpus"}, ctlEnv(p))
	if err != nil {
		return nil, err
	}
	var rows []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			rows = append(rows, line)
		}
	}
	return rows, nil
}

// SSHBootstrap installs a user's Blackburn key and replaces only the Host
// blackburn block, leaving all other SSH configuration intact.
func SSHBootstrap(home string, run Runner) error {
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return err
		}
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		return err
	}
	key := filepath.Join(sshDir, "blackburn_ed25519")
	if err := ensureSSHKey(key, run); err != nil {
		return err
	}
	known := filepath.Join(sshDir, "known_hosts_blackburn")
	if err := writeSSHConfig(home, 2226, nil); err != nil {
		return err
	}
	if _, err := os.Stat(known); os.IsNotExist(err) {
		if err = os.WriteFile(known, nil, 0600); err != nil {
			return err
		}
	}
	return nil
}

func ensureSSHKey(key string, run Runner) error {
	if _, err := os.Stat(key); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	_, err := execute(context.Background(), run, []string{"ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key}, nil)
	if err != nil {
		return err
	}
	if _, err = os.Stat(key); err != nil {
		return fmt.Errorf("ssh-keygen did not create %s: %w", key, err)
	}
	return nil
}

func Next(existing []string) string {
	used := map[string]bool{}
	for _, n := range existing {
		used[n] = true
	}
	if !used["mac"] {
		return "mac"
	}
	for n := 2; ; n++ {
		candidate := "mac-" + strconv.Itoa(n)
		if !used[candidate] {
			return candidate
		}
	}
}
