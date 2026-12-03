package vm

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"blackburn/internal/config"
)

type Paths struct {
	Home                                  string
	DataDir, ReimsDataDir, BinDir, RunDir string
	LogsDir, ShotsDir, SrcDir             string
	ConfigDir, ReimsConfigDir             string
	VMName, VMDir, VMRunDir               string
	Runtime, Container, Docker            string
	RenderNode                            string
	NVIDIA                                bool
}

func validVMName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func ResolvePaths(cfg config.Config) Paths { return ResolvePathsFrom(cfg, os.Environ()) }

// ResolvePathsFrom allows callers and tests to resolve the same documented
// environment overrides without mutating process-global environment state.
func ResolvePathsFrom(cfg config.Config, environment []string) Paths {
	env := map[string]string{}
	for _, entry := range environment {
		k, v, ok := strings.Cut(entry, "=")
		if ok {
			env[k] = v
		}
	}
	home, _ := os.UserHomeDir()
	if env["HOME"] != "" {
		home = env["HOME"]
	}
	if home == "" {
		home = "."
	}
	dataHome := env["XDG_DATA_HOME"]
	if !filepath.IsAbs(dataHome) {
		dataHome = filepath.Join(home, ".local", "share")
	}
	data := env["BLACKBURN_DATA_DIR"]
	if data == "" {
		data = cfg.DataDir
	}
	if data == "" {
		data = filepath.Join(dataHome, "blackburn")
	}
	configHome := env["XDG_CONFIG_HOME"]
	if !filepath.IsAbs(configHome) {
		configHome = filepath.Join(home, ".config")
	}
	vmName := env["BLACKBURN_VM"]
	if vmName == "" {
		vmName = cfg.VMName
	}
	if vmName == "" {
		vmName = "mac"
	}
	runtime := env["BLACKBURN_RUNTIME"]
	if runtime == "" {
		runtime = cfg.Runtime
	}
	if runtime == "" {
		runtime = "host"
	}
	container := env["BLACKBURN_CONTAINER"]
	if container == "" {
		container = "blackburn-vm"
	}
	docker := env["BLACKBURN_CONTAINER_BIN"]
	if docker == "" {
		docker = "docker"
	}
	renderNode := env["BLACKBURN_RENDER_NODE"]
	if renderNode == "" {
		renderNode = "/dev/dri/renderD128"
	}
	return Paths{
		Home:    home,
		DataDir: data, ReimsDataDir: filepath.Join(data, "reims"),
		BinDir: filepath.Join(data, "bin"), RunDir: filepath.Join(data, "run"),
		LogsDir: filepath.Join(data, "logs"), ShotsDir: filepath.Join(data, "shots"),
		SrcDir: filepath.Join(data, "src"), ConfigDir: filepath.Join(configHome, "blackburn"),
		ReimsConfigDir: filepath.Join(configHome, "blackburn", "reims"),
		VMName:         vmName, VMDir: filepath.Join(data, "reims", "vms", vmName),
		VMRunDir: filepath.Join(data, "run", vmName), Runtime: runtime,
		Container: container, Docker: docker, RenderNode: renderNode,
		NVIDIA: env["BLACKBURN_NVIDIA"] == "1" || strings.EqualFold(env["BLACKBURN_NVIDIA"], "true"),
	}
}

func (p Paths) ViewStatePath() string        { return filepath.Join(p.VMRunDir, "view-state") }
func (p Paths) ViewPath() string             { return filepath.Join(p.VMRunDir, "view") }
func (p Paths) ResolutionPath() string       { return filepath.Join(p.VMRunDir, "resolution") }
func (p Paths) ViewerCapabilityPath() string { return filepath.Join(p.VMRunDir, "viewer-capability") }
func (p Paths) CapabilitiesPath() string {
	return filepath.Join(p.ReimsDataDir, "qemu", "current", ".blackburn-capabilities")
}

func (p Paths) ensure() error {
	if !validVMName(p.VMName) {
		return fmt.Errorf("invalid VM name %q", p.VMName)
	}
	if !filepath.IsAbs(p.DataDir) {
		return fmt.Errorf("data directory must be absolute")
	}
	if p.Runtime != "host" && p.Runtime != "container" {
		return fmt.Errorf("runtime must be host or container")
	}
	for _, dir := range []string{p.ReimsDataDir, p.BinDir, p.RunDir, p.LogsDir, p.ShotsDir, p.SrcDir, p.ReimsConfigDir, p.VMDir, p.VMRunDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	return nil
}
