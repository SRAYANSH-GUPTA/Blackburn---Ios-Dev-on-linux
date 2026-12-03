package vm

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

func (e *HostEngine) DoctorChecks(ctx context.Context) []Check {
	return doctorChecks(ctx, e.Paths, e.Run)
}
func (e *ContainerEngine) DoctorChecks(ctx context.Context) []Check {
	return doctorChecks(ctx, e.Paths, e.Run)
}

func doctorChecks(ctx context.Context, p Paths, run Runner) []Check {
	checks := []Check{}
	add := func(name string, ok bool, detail string) {
		checks = append(checks, Check{Name: name, OK: ok, Detail: detail})
	}
	for _, device := range []string{"/dev/kvm", "/dev/udmabuf", p.RenderNode} {
		f, err := os.OpenFile(device, os.O_RDWR, 0)
		if err == nil {
			_ = f.Close()
		}
		detail := "read/write access required"
		if err == nil {
			detail = device
		}
		add(device, err == nil, detail)
	}
	release, err := os.ReadFile("/proc/sys/kernel/osrelease")
	kernel := strings.TrimSpace(string(release))
	add("linux_kernel", err == nil && kernelAtLeast(kernel, MinLinuxKernel), fmt.Sprintf("%s (requires %s)", kernel, MinLinuxKernel))
	out, err := execute(ctx, run, []string{"vulkaninfo", "--summary"}, nil)
	driver, vulkan := matchingVulkanDriver(out)
	detail := "requires Intel ANV, AMD RADV, or NVIDIA Vulkan"
	if err == nil && vulkan {
		detail = driver
	}
	add("vulkan", err == nil && vulkan, detail)
	for _, name := range []string{"reims-ctl", "reims-util"} {
		path, found := executablePath(p, name)
		add(name, found, path)
	}
	qemu := filepath.Join(p.ReimsDataDir, "qemu", "current")
	_, err = os.Stat(qemu)
	add("qemu", err == nil, qemu)
	if p.Runtime == "container" {
		out, err = execute(ctx, run, []string{p.Docker, "--version"}, nil)
		add("container_engine", err == nil, strings.TrimSpace(out))
	}
	return checks
}

func executablePath(p Paths, name string) (string, bool) {
	home := p.Home
	if home == "" {
		home = os.Getenv("HOME")
	}
	for _, path := range []string{filepath.Join(p.BinDir, name), filepath.Join(home, ".cargo", "bin", name)} {
		if st, err := os.Stat(path); err == nil && !st.IsDir() && st.Mode()&0111 != 0 {
			return path, true
		}
	}
	path, err := exec.LookPath(name)
	return path, err == nil
}

func kernelAtLeast(release, minimum string) bool {
	parts := func(s string) []int {
		words := strings.Split(strings.SplitN(s, "-", 2)[0], ".")
		out := make([]int, len(words))
		for i, w := range words {
			out[i], _ = strconv.Atoi(w)
		}
		return out
	}
	a, b := parts(release), parts(minimum)
	for i := 0; i < min(len(a), len(b)); i++ {
		if a[i] > b[i] {
			return true
		}
		if a[i] < b[i] {
			return false
		}
	}
	return len(a) >= len(b)
}

var (
	vulkanDriverNamePattern = regexp.MustCompile(`(?i)^\s*driverName\s*=\s*(?:Intel open-source Mesa driver|.*anv.*|radv|AMD open-source driver|Mesa RADV|NVIDIA.*|NVK|Mesa NVK)\s*$`)
	vulkanDriverIDPattern   = regexp.MustCompile(`(?i)^\s*driverID\s*=\s*(?:DRIVER_ID_INTEL_OPEN_SOURCE_MESA|DRIVER_ID_MESA_RADV|DRIVER_ID_NVIDIA_PROPRIETARY|DRIVER_ID_MESA_NVK)\s*$`)
)

func matchingVulkanDriver(out string) (string, bool) {
	idMatch := ""
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if strings.Contains(lower, "llvmpipe") || strings.Contains(lower, "lavapipe") {
			continue
		}
		if vulkanDriverNamePattern.MatchString(trimmed) {
			return trimmed, true
		}
		if idMatch == "" && vulkanDriverIDPattern.MatchString(trimmed) {
			idMatch = trimmed
		}
	}
	if idMatch != "" {
		return idMatch, true
	}
	return "", false
}
