package ecosystem

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"blackburn/internal/config"
)

type DeviceManager struct {
	Run func(ctx context.Context, args, env []string) (string, error)
	Env []string
}
type PhysicalDevice struct{ Identifier, Name, Model, OSVersion, Connection, State string }
type DeviceResult struct {
	DeviceID, ArtifactPath, BundleID, RemotePath, Output string
	Commands                                             [][]string
	DryRun                                               bool
}

func (m DeviceManager) ListDevices(ctx context.Context, ep config.Endpoint) ([]PhysicalDevice, error) {
	if e := validateEndpoint(ep); e != nil {
		return nil, e
	}
	out, e := execute(ctx, m.Run, m.Env, [][]string{ssh(ep, "xcrun devicectl list devices --json-output -")}, false)
	if e != nil {
		return nil, e
	}
	var doc struct {
		Result struct {
			Devices []struct {
				Identifier       string `json:"identifier"`
				DeviceProperties struct {
					Name      string `json:"name"`
					OSVersion string `json:"osVersionNumber"`
				} `json:"deviceProperties"`
				HardwareProperties struct {
					UDID          string `json:"udid"`
					MarketingName string `json:"marketingName"`
					ProductType   string `json:"productType"`
				} `json:"hardwareProperties"`
				ConnectionProperties struct {
					TransportType string `json:"transportType"`
					TunnelState   string `json:"tunnelState"`
					PairingState  string `json:"pairingState"`
				} `json:"connectionProperties"`
				Name, Model, OSVersion, Connection, State string
			} `json:"devices"`
		} `json:"result"`
	}
	// Ignore the human-readable status table preceding devicectl's JSON output.
	start := strings.Index(out, "{")
	if start < 0 {
		return nil, errors.New("devicectl returned no JSON")
	}
	if e = json.Unmarshal([]byte(out[start:]), &doc); e != nil {
		return nil, fmt.Errorf("devicectl JSON: %w", e)
	}
	if doc.Result.Devices == nil {
		return nil, errors.New("devicectl JSON missing result.devices")
	}
	devices := make([]PhysicalDevice, 0, len(doc.Result.Devices))
	for _, d := range doc.Result.Devices {
		id := d.Identifier
		if id == "" {
			id = d.HardwareProperties.UDID
		}
		if id == "" {
			return nil, errors.New("devicectl device missing identifier")
		}
		name := d.DeviceProperties.Name
		if name == "" {
			name = d.Name
		}
		model := d.HardwareProperties.MarketingName
		if model == "" {
			model = d.HardwareProperties.ProductType
		}
		if model == "" {
			model = d.Model
		}
		version := d.DeviceProperties.OSVersion
		if version == "" {
			version = d.OSVersion
		}
		connection := d.ConnectionProperties.TransportType
		if connection == "" {
			connection = d.Connection
		}
		state := d.ConnectionProperties.TunnelState
		if state == "" {
			state = d.ConnectionProperties.PairingState
		}
		if state == "" {
			state = d.State
		}
		devices = append(devices, PhysicalDevice{id, name, model, version, connection, state})
	}
	return devices, nil
}
func deviceArgument(s string) error {
	if strings.TrimSpace(s) == "" || strings.HasPrefix(s, "-") || strings.ContainsAny(s, "\x00\r\n") {
		return errors.New("invalid device identifier or bundle ID")
	}
	return nil
}
func (m DeviceManager) Install(ctx context.Context, ep config.Endpoint, deviceID, artifactPath string, dryRun bool) (DeviceResult, error) {
	r := DeviceResult{DeviceID: deviceID, ArtifactPath: artifactPath, DryRun: dryRun}
	if e := validateEndpoint(ep); e != nil {
		return r, e
	}
	if e := deviceArgument(deviceID); e != nil {
		return r, e
	}
	abs, e := filepath.Abs(artifactPath)
	if e != nil {
		return r, e
	}
	st, e := os.Stat(abs)
	if e != nil {
		return r, e
	}
	ext := filepath.Ext(abs)
	if (ext != ".ipa" && ext != ".app") || (ext == ".ipa" && !st.Mode().IsRegular()) || (ext == ".app" && !st.IsDir()) {
		return r, errors.New("artifact must be an .ipa file or .app directory")
	}
	var token [12]byte
	if _, e = rand.Read(token[:]); e != nil {
		return r, e
	}
	remote := ".blackburn/tmp/device-" + hex.EncodeToString(token[:])
	r.RemotePath = "~/" + remote + "/" + filepath.Base(abs)
	base := `"$HOME"/` + quote(remote)
	script := "stage=" + base + "\ntrap 'rm -rf -- \"$stage\"' EXIT\napp=\"$stage\"/" + quote(filepath.Base(abs)) + "\n"
	if ext == ".ipa" {
		script += "/usr/bin/ditto -x -k \"$app\" \"$stage/unpacked\"\nset -- \"$stage\"/unpacked/Payload/*.app\n[ \"$#\" -eq 1 ] && [ -d \"$1\" ] || { echo 'IPA must contain one app' >&2; exit 1; }\napp=$1\n"
	}
	script += "xcrun devicectl device install app --device " + quote(deviceID) + " \"$app\"\n"
	r.Commands = [][]string{ssh(ep, "mkdir -p "+base), {"rsync", "-az", "-e", "ssh -o BatchMode=yes", "--", abs, ep.SSH + ":" + remote + "/"}, ssh(ep, script)}
	r.Output, e = execute(ctx, m.Run, m.Env, r.Commands, dryRun)
	if e != nil && !dryRun {
		// A failed transfer never reaches the remote EXIT trap.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		_, cleanupErr := execute(cleanupCtx, m.Run, m.Env, [][]string{ssh(ep, "rm -rf -- "+base)}, false)
		e = errors.Join(e, cleanupErr)
	}
	return r, e
}
func (m DeviceManager) Launch(ctx context.Context, ep config.Endpoint, deviceID, bundleID string, dryRun bool) (DeviceResult, error) {
	r := DeviceResult{DeviceID: deviceID, BundleID: bundleID, DryRun: dryRun}
	if e := validateEndpoint(ep); e != nil {
		return r, e
	}
	if e := deviceArgument(deviceID); e != nil {
		return r, e
	}
	if e := deviceArgument(bundleID); e != nil {
		return r, e
	}
	r.Commands = [][]string{ssh(ep, "xcrun devicectl device process launch --device "+quote(deviceID)+" "+quote(bundleID))}
	var e error
	r.Output, e = execute(ctx, m.Run, m.Env, r.Commands, dryRun)
	return r, e
}
