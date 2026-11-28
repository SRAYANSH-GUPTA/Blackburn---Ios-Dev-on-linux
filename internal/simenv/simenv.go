// Package simenv controls a macOS simulator over SSH.
package simenv

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"blackburn/internal/config"
)

type Runner func(ctx context.Context, args, env []string) (string, error)
type Controller struct {
	Run Runner
	Env []string
}
type PlanResult struct {
	SchemaVersion int        `json:"schema_version"`
	DryRun        bool       `json:"dry_run"`
	Commands      [][]string `json:"commands"`
	Output        string     `json:"output,omitempty"`
	Value         any        `json:"value,omitempty"`
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func shell(args ...string) string {
	q := make([]string, len(args))
	for i, s := range args {
		q[i] = quote(s)
	}
	return strings.Join(q, " ")
}

var sshTarget = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@+:\[\]-]*$`)
var mediaExtension = regexp.MustCompile(`^\.[A-Za-z0-9]+$`)
var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

func validate(ep config.Endpoint, udid string) error {
	if !sshTarget.MatchString(ep.SSH) || ep.SSH == "" || strings.HasPrefix(ep.SSH, "-") || strings.ContainsFunc(ep.SSH, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("invalid SSH endpoint")
	}
	if !identifier.MatchString(udid) {
		return fmt.Errorf("invalid simulator UDID %q", udid)
	}
	return nil
}
func bundle(s string) error {
	if !identifier.MatchString(s) {
		return fmt.Errorf("invalid bundle ID %q", s)
	}
	return nil
}
func ssh(ep config.Endpoint, script string) []string {
	return []string{"ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", ep.SSH, script}
}
func (c Controller) run(ctx context.Context, args []string) (string, error) {
	env := c.Env
	if env == nil {
		env = os.Environ()
	}
	if c.Run != nil {
		return c.Run(ctx, args, env)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, e := cmd.Output()
	if e != nil {
		return string(b), fmt.Errorf("%s failed: %w: %s", args[0], e, strings.TrimSpace(stderr.String()))
	}
	return string(b), nil
}
func (c Controller) script(ctx context.Context, ep config.Endpoint, udid, script string, dry bool) (PlanResult, error) {
	p := PlanResult{SchemaVersion: 1, DryRun: dry}
	if e := validate(ep, udid); e != nil {
		return p, e
	}
	p.Commands = [][]string{ssh(ep, script)}
	if dry {
		return p, nil
	}
	var e error
	p.Output, e = c.run(ctx, p.Commands[0])
	return p, e
}
func (c Controller) sim(ctx context.Context, ep config.Endpoint, udid string, dry bool, args ...string) (PlanResult, error) {
	return c.script(ctx, ep, udid, shell(append([]string{"xcrun", "simctl"}, args...)...), dry)
}
func encoded(data []byte) string {
	return "printf %s " + quote(base64.StdEncoding.EncodeToString(data)) + " | base64 -D"
}
func (c Controller) Push(ctx context.Context, ep config.Endpoint, udid, bundleID string, payload []byte, dry bool) (PlanResult, error) {
	if e := bundle(bundleID); e != nil {
		return PlanResult{}, e
	}
	var obj map[string]any
	if e := json.Unmarshal(payload, &obj); e != nil {
		return PlanResult{}, fmt.Errorf("invalid push JSON: %w", e)
	}
	if _, ok := obj["aps"].(map[string]any); !ok {
		return PlanResult{}, fmt.Errorf("push requires an aps object")
	}
	return c.script(ctx, ep, udid, encoded(payload)+" | "+shell("xcrun", "simctl", "push", udid, bundleID, "-"), dry)
}
func (c Controller) OpenURL(ctx context.Context, ep config.Endpoint, udid, raw string, dry bool) (PlanResult, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme == "" || strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return PlanResult{}, fmt.Errorf("invalid URL %q", raw)
	}
	return c.sim(ctx, ep, udid, dry, "openurl", udid, raw)
}
func contains(s, list string) bool {
	for _, v := range strings.Fields(list) {
		if v == s {
			return true
		}
	}
	return false
}
func (c Controller) Privacy(ctx context.Context, ep config.Endpoint, udid, action, service, bundleID string, dry bool) (PlanResult, error) {
	if !contains(action, "grant revoke reset") || !contains(service, "all calendar contacts-limited contacts location location-always photos-add photos media-library microphone motion reminders siri camera notifications") {
		return PlanResult{}, fmt.Errorf("invalid privacy action or service")
	}
	if bundleID != "" || action != "reset" || service != "all" {
		if e := bundle(bundleID); e != nil {
			return PlanResult{}, e
		}
	}
	args := []string{"privacy", udid, action, service}
	if bundleID != "" {
		args = append(args, bundleID)
	}
	return c.sim(ctx, ep, udid, dry, args...)
}
func coordinates(lat, lon float64) (string, error) {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.IsInf(lat, 0) || math.IsInf(lon, 0) || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return "", fmt.Errorf("invalid coordinates")
	}
	return strconv.FormatFloat(lat, 'f', -1, 64) + "," + strconv.FormatFloat(lon, 'f', -1, 64), nil
}
func gpxPoints(path string) ([]string, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	d := xml.NewDecoder(f)
	var points []string
	depth, roots := 0, 0
	for {
		t, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, fmt.Errorf("invalid GPX: %w", e)
		}
		switch v := t.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
				if roots != 1 || v.Name.Local != "gpx" {
					return nil, fmt.Errorf("expected one GPX root")
				}
			}
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(v)) != "" {
				return nil, fmt.Errorf("invalid text outside GPX root")
			}
		}
		s, ok := t.(xml.StartElement)
		if !ok || !contains(s.Name.Local, "wpt trkpt rtept") {
			continue
		}
		var lat, lon string
		for _, a := range s.Attr {
			switch a.Name.Local {
			case "lat":
				lat = a.Value
			case "lon":
				lon = a.Value
			}
		}
		a, e := strconv.ParseFloat(lat, 64)
		if e != nil {
			return nil, fmt.Errorf("invalid GPX latitude")
		}
		b, e := strconv.ParseFloat(lon, 64)
		if e != nil {
			return nil, fmt.Errorf("invalid GPX longitude")
		}
		p, e := coordinates(a, b)
		if e != nil {
			return nil, e
		}
		points = append(points, p)
	}
	if len(points) == 0 {
		return nil, fmt.Errorf("GPX contains no points")
	}
	return points, nil
}
func (c Controller) Location(ctx context.Context, ep config.Endpoint, udid, op string, lat, lon float64, path string, dry bool) (PlanResult, error) {
	args := []string{"location", udid, op}
	switch op {
	case "set":
		p, e := coordinates(lat, lon)
		if e != nil {
			return PlanResult{}, e
		}
		args = append(args, p)
	case "clear":
	case "gpx":
		p, e := gpxPoints(path)
		if e != nil {
			return PlanResult{}, e
		}
		args = append([]string{"location", udid, "start"}, p...)
	default:
		return PlanResult{}, fmt.Errorf("invalid location operation")
	}
	return c.sim(ctx, ep, udid, dry, args...)
}
func (c Controller) Appearance(ctx context.Context, ep config.Endpoint, udid, mode string, dry bool) (PlanResult, error) {
	if !contains(mode, "dark light") {
		return PlanResult{}, fmt.Errorf("invalid appearance")
	}
	return c.sim(ctx, ep, udid, dry, "ui", udid, "appearance", mode)
}
func (c Controller) ContentSize(ctx context.Context, ep config.Endpoint, udid, size string, dry bool) (PlanResult, error) {
	if !contains(size, "extra-small small medium large extra-large extra-extra-large extra-extra-extra-large accessibility-medium accessibility-large accessibility-extra-large accessibility-extra-extra-large accessibility-extra-extra-extra-large increment decrement") {
		return PlanResult{}, fmt.Errorf("invalid content size")
	}
	return c.sim(ctx, ep, udid, dry, "ui", udid, "content_size", size)
}

// Zero numeric options select the clean status bar defaults.
type StatusBarOptions struct {
	Time, DataNetwork, WifiMode, CellularMode, BatteryState string
	WifiBars, CellularBars, BatteryLevel                    int
}

func (c Controller) StatusBar(ctx context.Context, ep config.Endpoint, udid string, o StatusBarOptions, clear, dry bool) (PlanResult, error) {
	if clear {
		return c.sim(ctx, ep, udid, dry, "status_bar", udid, "clear")
	}
	args := []string{"status_bar", udid, "override"}
	fields := []struct{ flag, value, def, allowed string }{{"--time", o.Time, "9:41", ""}, {"--dataNetwork", o.DataNetwork, "wifi", "hide wifi 3g 4g LTE LTE+ 5g 5g+ 5gUW 5gUC"}, {"--wifiMode", o.WifiMode, "active", "searching failed active"}, {"--cellularMode", o.CellularMode, "active", "searching failed active"}, {"--batteryState", o.BatteryState, "charged", "charging charged discharging"}}
	for _, f := range fields {
		v := f.value
		if v == "" {
			v = f.def
		}
		if f.allowed != "" && !contains(v, f.allowed) {
			return PlanResult{}, fmt.Errorf("invalid %s", f.flag)
		}
		if f.flag == "--time" {
			if _, e := time.Parse("15:04", v); e != nil {
				return PlanResult{}, fmt.Errorf("invalid status bar time")
			}
		}
		args = append(args, f.flag, v)
	}
	for _, f := range []struct {
		flag        string
		v, def, max int
	}{{"--wifiBars", o.WifiBars, 3, 3}, {"--cellularBars", o.CellularBars, 4, 4}, {"--batteryLevel", o.BatteryLevel, 100, 100}} {
		if f.v < 0 || f.v > f.max {
			return PlanResult{}, fmt.Errorf("invalid %s", f.flag)
		}
		if f.v == 0 {
			f.v = f.def
		}
		args = append(args, f.flag, strconv.Itoa(f.v))
	}
	return c.sim(ctx, ep, udid, dry, args...)
}
func (c Controller) AddMedia(ctx context.Context, ep config.Endpoint, udid, local string, dry bool) (p PlanResult, err error) {
	if err = validate(ep, udid); err != nil {
		return p, err
	}
	abs, e := filepath.Abs(local)
	if e != nil {
		return p, e
	}
	st, e := os.Stat(abs)
	if e != nil {
		return p, e
	}
	if !st.Mode().IsRegular() {
		return p, fmt.Errorf("media must be a regular file")
	}
	dir := fmt.Sprintf(".blackburn/tmp/media-%d", time.Now().UnixNano())
	ext := filepath.Ext(abs)
	if ext != "" && !mediaExtension.MatchString(ext) {
		return p, fmt.Errorf("invalid media extension")
	}
	remote := dir + "/media" + ext
	p = PlanResult{SchemaVersion: 1, DryRun: dry, Commands: [][]string{ssh(ep, "umask 077; mkdir -p "+quote(dir)), {"scp", "-q", "--", abs, ep.SSH + ":" + remote}, ssh(ep, "trap "+quote("rm -rf "+quote(dir))+" EXIT; "+shell("xcrun", "simctl", "addmedia", udid, remote))}}
	if dry {
		return p, nil
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, e := c.run(ctx, ssh(ep, "rm -rf "+quote(dir)))
		if err == nil {
			err = e
		}
	}()
	for _, cmd := range p.Commands {
		p.Output, err = c.run(ctx, cmd)
		if err != nil {
			return p, err
		}
	}
	return p, nil
}
func (c Controller) AddRootCert(ctx context.Context, ep config.Endpoint, udid, path string, dry bool) (PlanResult, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return PlanResult{}, e
	}
	block, _ := pem.Decode(b)
	if block == nil || block.Type != "CERTIFICATE" {
		return PlanResult{}, fmt.Errorf("expected PEM CERTIFICATE")
	}
	if _, e = x509.ParseCertificate(block.Bytes); e != nil {
		return PlanResult{}, fmt.Errorf("invalid certificate: %w", e)
	}
	script := "set -e; umask 077; mkdir -p \"$HOME/.blackburn/tmp\"; tmp=$(mktemp \"$HOME/.blackburn/tmp/cert-XXXXXX\"); trap 'rm -f \"$tmp\"' EXIT; " + encoded(b) + " > \"$tmp\"; chmod 600 \"$tmp\"; " + shell("xcrun", "simctl", "keychain", udid, "add-root-cert") + " \"$tmp\""
	return c.script(ctx, ep, udid, script, dry)
}
func (c Controller) AppContainer(ctx context.Context, ep config.Endpoint, udid, bundleID, kind string) (PlanResult, error) {
	if e := bundle(bundleID); e != nil {
		return PlanResult{}, e
	}
	if !contains(kind, "data app groups") {
		return PlanResult{}, fmt.Errorf("invalid container kind")
	}
	p, e := c.sim(ctx, ep, udid, false, "get_app_container", udid, bundleID, kind)
	p.Value = strings.TrimSpace(p.Output)
	return p, e
}
func (c Controller) ReadDefaults(ctx context.Context, ep config.Endpoint, udid, bundleID string) (PlanResult, error) {
	if e := bundle(bundleID); e != nil {
		return PlanResult{}, e
	}
	p, e := c.script(ctx, ep, udid, "set -o pipefail; "+shell("xcrun", "simctl", "spawn", udid, "defaults", "export", bundleID, "-")+" | plutil -convert json -o - -", false)
	if e != nil {
		return p, e
	}
	var v map[string]any
	if e = json.Unmarshal([]byte(p.Output), &v); e != nil {
		return p, fmt.Errorf("invalid defaults JSON: %w", e)
	}
	if v == nil {
		return p, fmt.Errorf("defaults must be a JSON object")
	}
	p.Value = v
	return p, nil
}
func (c Controller) ClipboardCopy(ctx context.Context, ep config.Endpoint, udid, text string, dry bool) (PlanResult, error) {
	return c.script(ctx, ep, udid, encoded([]byte(text))+" | "+shell("xcrun", "simctl", "pbcopy", udid), dry)
}
func (c Controller) ClipboardPaste(ctx context.Context, ep config.Endpoint, udid string) (PlanResult, error) {
	return c.sim(ctx, ep, udid, false, "pbpaste", udid)
}
