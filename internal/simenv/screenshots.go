package simenv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"blackburn/internal/config"
)

type ScreenshotSpec struct {
	Name        string `json:"name"`
	DeepLink    string `json:"deep_link,omitempty"`
	Appearance  string `json:"appearance,omitempty"`
	ContentSize string `json:"content_size,omitempty"`
}
type ScreenshotSuiteOptions struct {
	Devices        []string         `json:"devices"`
	Screens        []ScreenshotSpec `json:"screens"`
	BundleID       string           `json:"bundle_id,omitempty"`
	OutputDir      string           `json:"output_dir"`
	CleanStatusBar bool             `json:"clean_status_bar"`
	DryRun         bool             `json:"dry_run"`
}
type ScreenshotEntry struct {
	Device string `json:"device"`
	UDID   string `json:"udid"`
	Screen string `json:"screen"`
	Path   string `json:"path"`
}
type ScreenshotManifest struct {
	SchemaVersion int               `json:"schema_version"`
	DryRun        bool              `json:"dry_run"`
	Commands      [][]string        `json:"commands"`
	Screenshots   []ScreenshotEntry `json:"screenshots"`
	ManifestPath  string            `json:"manifest_path"`
}

func deviceClass(s string) bool { return contains(s, "6.9 6.5 13-ipad") }
func classMatches(class, name string) bool {
	switch class {
	case "6.9":
		return strings.Contains(name, "Pro Max") && (strings.Contains(name, "16") || strings.Contains(name, "17"))
	case "6.5":
		return name == "iPhone XS Max" || name == "iPhone 11 Pro Max"
	case "13-ipad":
		return strings.Contains(name, "iPad") && strings.Contains(name, "13-inch")
	}
	return false
}
func resolveDevice(raw, class string) (string, error) {
	var list struct {
		Devices map[string][]struct {
			Name      string `json:"name"`
			UDID      string `json:"udid"`
			State     string `json:"state"`
			Available bool   `json:"isAvailable"`
		} `json:"devices"`
	}
	if e := json.Unmarshal([]byte(raw), &list); e != nil {
		return "", fmt.Errorf("invalid simulator list: %w", e)
	}
	// Prefer a booted match; fail on ambiguous unbooted matches rather than selecting a random runtime.
	var matches, booted []string
	for _, devices := range list.Devices {
		for _, d := range devices {
			if d.Available && classMatches(class, d.Name) {
				matches = append(matches, d.UDID)
				if d.State == "Booted" {
					booted = append(booted, d.UDID)
				}
			}
		}
	}
	if len(booted) == 1 {
		return booted[0], nil
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	return "", fmt.Errorf("device class %q has %d matches; pass an explicit UDID", class, len(matches))
}

// CaptureScreenshotSuite uses the default process runner. Use Controller for an injected runner.
func CaptureScreenshotSuite(ctx context.Context, ep config.Endpoint, opts ScreenshotSuiteOptions) (ScreenshotManifest, error) {
	return (Controller{}).CaptureScreenshotSuite(ctx, ep, opts)
}
func (c Controller) CaptureScreenshotSuite(ctx context.Context, ep config.Endpoint, o ScreenshotSuiteOptions) (m ScreenshotManifest, err error) {
	m = ScreenshotManifest{SchemaVersion: 1, DryRun: o.DryRun, ManifestPath: filepath.Join(o.OutputDir, "manifest.json")}
	if e := validate(ep, "booted"); e != nil {
		return m, e
	}
	if o.OutputDir == "" || len(o.Screens) == 0 {
		return m, fmt.Errorf("output directory and screens are required")
	}
	if o.BundleID != "" {
		if e := bundle(o.BundleID); e != nil {
			return m, e
		}
	}
	if len(o.Devices) == 0 {
		o.Devices = []string{"booted"}
	}
	// Validate the entire suite before changing a simulator or creating output files.
	seen := map[string]bool{}
	for _, dev := range o.Devices {
		if e := validate(ep, dev); e != nil {
			return m, e
		}
		if dev == "." || dev == ".." {
			return m, fmt.Errorf("invalid device name")
		}
		for _, s := range o.Screens {
			if !identifier.MatchString(s.Name) || s.Name == "." || s.Name == ".." {
				return m, fmt.Errorf("invalid screenshot name")
			}
			key := dev + "-" + s.Name
			if seen[key] {
				return m, fmt.Errorf("duplicate screenshot %q", key)
			}
			seen[key] = true
			if s.DeepLink != "" {
				if _, e := c.OpenURL(ctx, ep, "booted", s.DeepLink, true); e != nil {
					return m, e
				}
			}
			if s.Appearance != "" {
				if _, e := c.Appearance(ctx, ep, "booted", s.Appearance, true); e != nil {
					return m, e
				}
			}
			if s.ContentSize != "" {
				if _, e := c.ContentSize(ctx, ep, "booted", s.ContentSize, true); e != nil {
					return m, e
				}
			}
		}
	}
	if !o.DryRun {
		if e := os.MkdirAll(o.OutputDir, 0700); e != nil {
			return m, e
		}
	}
	var cleanups [][]string
	defer func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cmd := cleanups[i]
			m.Commands = append(m.Commands, cmd)
			if !o.DryRun {
				cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				_, e := c.run(cleanupCtx, cmd)
				cancel()
				err = errors.Join(err, e)
			}
		}
		if err == nil && !o.DryRun {
			b, e := json.MarshalIndent(m, "", "  ")
			if e == nil {
				e = config.Atomic(m.ManifestPath, append(b, '\n'))
			}
			err = e
		}
	}()
	execute := func(cmd []string) (string, error) {
		m.Commands = append(m.Commands, cmd)
		if o.DryRun {
			return "", nil
		}
		return c.run(ctx, cmd)
	}
	apply := func(p PlanResult, e error) error { m.Commands = append(m.Commands, p.Commands...); return e }
	for _, dev := range o.Devices {
		udid := dev
		if deviceClass(dev) {
			raw, e := execute(ssh(ep, shell("xcrun", "simctl", "list", "devices", "-j")))
			if e != nil {
				return m, e
			}
			if o.DryRun {
				// Dry plans retain a resolution token because device inventory requires SSH.
				udid = "resolve-" + dev
			} else {
				udid, e = resolveDevice(raw, dev)
				if e != nil {
					return m, e
				}
				if e = validate(ep, udid); e != nil {
					return m, e
				}
			}
		}
		if o.CleanStatusBar {
			cleanups = append(cleanups, ssh(ep, shell("xcrun", "simctl", "status_bar", udid, "clear")))
			if e := apply(c.StatusBar(ctx, ep, udid, StatusBarOptions{}, false, o.DryRun)); e != nil {
				return m, e
			}
		}
		for _, s := range o.Screens {
			if s.Appearance != "" {
				if e := apply(c.Appearance(ctx, ep, udid, s.Appearance, o.DryRun)); e != nil {
					return m, e
				}
			}
			if s.ContentSize != "" {
				if e := apply(c.ContentSize(ctx, ep, udid, s.ContentSize, o.DryRun)); e != nil {
					return m, e
				}
			}
			if s.DeepLink != "" {
				if e := apply(c.OpenURL(ctx, ep, udid, s.DeepLink, o.DryRun)); e != nil {
					return m, e
				}
			}
			file := filepath.Join(o.OutputDir, dev+"-"+s.Name+".png")
			remote := fmt.Sprintf(".blackburn/tmp/screenshot-%d.png", time.Now().UnixNano())
			cleanup := ssh(ep, "rm -f "+quote(remote))
			cleanups = append(cleanups, cleanup)
			if _, e := execute(ssh(ep, "set -e; umask 077; mkdir -p .blackburn/tmp; "+shell("xcrun", "simctl", "io", udid, "screenshot", "--type=png", remote))); e != nil {
				return m, e
			}
			destination, e := filepath.Abs(file)
			if e != nil {
				return m, e
			}
			if _, e := execute([]string{"scp", "-q", "--", ep.SSH + ":" + remote, destination}); e != nil {
				return m, e
			}
			if !o.DryRun {
				f, e := os.Open(file)
				if e != nil {
					return m, e
				}
				_, e = png.Decode(f)
				ce := f.Close()
				if e != nil {
					return m, fmt.Errorf("invalid screenshot PNG: %w", e)
				}
				if ce != nil {
					return m, ce
				}
			}
			m.Screenshots = append(m.Screenshots, ScreenshotEntry{Device: dev, UDID: udid, Screen: s.Name, Path: file})
		}
	}
	return m, nil
}
