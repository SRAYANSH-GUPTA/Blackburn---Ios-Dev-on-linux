package vm

import (
	"fmt"
	"os"
	"strings"
)

type ViewCapabilities struct {
	Detach  bool `json:"detach"`
	Viewer  bool `json:"viewer"`
	Running bool `json:"running"`
}

func (e *HostEngine) ViewGet() (string, error)         { return viewGet(e.Paths) }
func (e *ContainerEngine) ViewGet() (string, error)    { return viewGet(e.Paths) }
func (e *HostEngine) ViewSet(target string) error      { return viewSet(e.Paths, target) }
func (e *ContainerEngine) ViewSet(target string) error { return viewSet(e.Paths, target) }
func (e *HostEngine) ViewCapabilities(running bool) (ViewCapabilities, error) {
	return viewCapabilities(e.Paths, running)
}
func (e *ContainerEngine) ViewCapabilities(running bool) (ViewCapabilities, error) {
	return viewCapabilities(e.Paths, running)
}

func viewGet(p Paths) (string, error) {
	b, err := os.ReadFile(p.ViewStatePath())
	if err != nil {
		return "", err
	}
	target := strings.TrimSpace(string(b))
	if target != "visible" && target != "hidden" {
		return "", fmt.Errorf("invalid view state %q", target)
	}
	return target, nil
}

func viewSet(p Paths, target string) error {
	switch target {
	case "visible", "attach", "native":
		target = "visible"
	case "hidden", "detach", "none":
		target = "hidden"
	default:
		return fmt.Errorf("view target must be visible or hidden")
	}
	if err := p.ensure(); err != nil {
		return err
	}
	if err := writeAtomic(p.ViewStatePath(), []byte(target+"\n"), 0600); err != nil {
		return err
	}
	value := "native\n"
	if target == "hidden" {
		value = "none\n"
	}
	return writeAtomic(p.ViewPath(), []byte(value), 0600)
}

func viewCapabilities(p Paths, running bool) (ViewCapabilities, error) {
	b, err := os.ReadFile(p.CapabilitiesPath())
	if err != nil && !os.IsNotExist(err) {
		return ViewCapabilities{}, err
	}
	result := ViewCapabilities{Detach: strings.Contains(string(b), "detach-v1"), Running: running}
	if running {
		b, err = os.ReadFile(p.ViewerCapabilityPath())
		if err != nil && !os.IsNotExist(err) {
			return result, err
		}
		result.Viewer = strings.TrimSpace(string(b)) == "native" || strings.TrimSpace(string(b)) == "detach-v1"
	}
	return result, nil
}
