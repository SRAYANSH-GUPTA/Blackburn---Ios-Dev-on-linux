// Package guest provisions the macOS development guest over SSH.
package guest

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"blackburn/internal/config"
	"blackburn/internal/simpool"
)

//go:embed scripts/blackburn-guest.sh
var script []byte

type Runner func(ctx context.Context, args, env []string) (string, error)

type Provisioner struct {
	Run Runner
	Env []string
}

type StagePlan struct {
	Commands   [][]string
	RemotePath string
}

var sshTarget = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@+:\[\]-]*$`)

func Script() []byte { return append([]byte(nil), script...) }

func ScriptVersion() string {
	h := sha256.Sum256(script)
	return hex.EncodeToString(h[:])[:16]
}

func validateEndpoint(ep config.Endpoint) error {
	if ep.SSH == "" || strings.HasPrefix(ep.SSH, "-") || !sshTarget.MatchString(ep.SSH) {
		return fmt.Errorf("invalid SSH endpoint")
	}
	return nil
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func shell(args ...string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = quote(arg)
	}
	return strings.Join(quoted, " ")
}

func (p Provisioner) env() []string {
	if p.Env != nil {
		return p.Env
	}
	return os.Environ()
}

func (p Provisioner) run(ctx context.Context, args []string) (string, error) {
	if p.Run != nil {
		return p.Run(ctx, args, p.env())
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = p.env()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return string(out), fmt.Errorf("%s failed: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func (p Provisioner) ssh(ep config.Endpoint, remote string) []string {
	args := append([]string{"ssh", "-T"}, simpool.ControlArgs(ep, "", p.env())...)
	return append(args, "--", ep.SSH, remote)
}

func (p Provisioner) deployScript(ep config.Endpoint) []string {
	encoded := base64.StdEncoding.EncodeToString(script)
	version := ScriptVersion()
	remote := `set -e; mkdir -p "$HOME/.blackburn"; tmp="$HOME/.blackburn/.blackburn-guest.$$"; printf %s ` + quote(encoded) + ` | base64 -D > "$tmp"; chmod 0755 "$tmp"; mv -f "$tmp" "$HOME/.blackburn/blackburn-guest"; version_tmp="$HOME/.blackburn/.blackburn-guest.sha256.$$"; printf '%s\n' ` + quote(version) + ` > "$version_tmp"; mv -f "$version_tmp" "$HOME/.blackburn/blackburn-guest.sha256"`
	return p.ssh(ep, remote)
}

func (p Provisioner) Deploy(ctx context.Context, ep config.Endpoint) error {
	if err := validateEndpoint(ep); err != nil {
		return err
	}
	_, err := p.run(ctx, p.deployScript(ep))
	return err
}

func (p Provisioner) StagePlan(ep config.Endpoint, localPath string) (StagePlan, error) {
	if err := validateEndpoint(ep); err != nil {
		return StagePlan{}, err
	}
	info, err := os.Stat(localPath)
	if err != nil {
		return StagePlan{}, err
	}
	if !info.Mode().IsRegular() {
		return StagePlan{}, fmt.Errorf("stage source must be a regular file")
	}
	absolute, err := filepath.Abs(localPath)
	if err != nil {
		return StagePlan{}, err
	}
	base := filepath.Base(absolute)
	remotePath := "~/.blackburn/downloads/" + base
	remoteDir := `mkdir -p "$HOME/.blackburn/downloads"`
	sshArgs := append([]string{"ssh", "-T"}, simpool.ControlArgs(ep, "", p.env())...)
	sshCommand := shell(sshArgs...)
	commands := [][]string{
		p.ssh(ep, remoteDir),
		{"rsync", "-az", "-e", sshCommand, "--", absolute, ep.SSH + ":.blackburn/downloads/" + base},
	}
	return StagePlan{Commands: commands, RemotePath: remotePath}, nil
}

func (p Provisioner) StageFile(ctx context.Context, ep config.Endpoint, localPath string) (string, error) {
	plan, err := p.StagePlan(ep, localPath)
	if err != nil {
		return "", err
	}
	for _, command := range plan.Commands {
		if _, err := p.run(ctx, command); err != nil {
			return "", err
		}
	}
	return plan.RemotePath, nil
}

func (p Provisioner) RunGuest(ctx context.Context, ep config.Endpoint, args ...string) (string, error) {
	if err := validateEndpoint(ep); err != nil {
		return "", err
	}
	if len(args) == 0 {
		return "", fmt.Errorf("guest subcommand is required")
	}
	for _, arg := range args {
		if arg == "" {
			return "", fmt.Errorf("guest arguments must be non-empty")
		}
	}
	check := `test -x "$HOME/.blackburn/blackburn-guest" && test "$(cat "$HOME/.blackburn/blackburn-guest.sha256" 2>/dev/null)" = ` + quote(ScriptVersion())
	if _, err := p.run(ctx, p.ssh(ep, check)); err != nil {
		if err := p.Deploy(ctx, ep); err != nil {
			return "", err
		}
	}
	remoteArgs := make([]string, 0, len(args)+1)
	remoteArgs = append(remoteArgs, `"$HOME/.blackburn/blackburn-guest"`)
	for _, arg := range args {
		if strings.HasPrefix(arg, "~/") {
			path := strings.TrimPrefix(arg, "~/")
			parts := strings.Split(path, "/")
			if path == "" {
				return "", fmt.Errorf("invalid guest home-relative path")
			}
			for _, part := range parts {
				if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "\\\x00\r\n") {
					return "", fmt.Errorf("invalid guest home-relative path")
				}
			}
			quoted := make([]string, len(parts))
			for i, part := range parts {
				quoted[i] = quote(part)
			}
			remoteArgs = append(remoteArgs, `"$HOME"/`+strings.Join(quoted, "/"))
		} else {
			remoteArgs = append(remoteArgs, quote(arg))
		}
	}
	return p.run(ctx, p.ssh(ep, strings.Join(remoteArgs, " ")))
}

func (p Provisioner) Prewarm(ctx context.Context, ep config.Endpoint) (string, error) {
	return p.RunGuest(ctx, ep, "prewarm")
}
