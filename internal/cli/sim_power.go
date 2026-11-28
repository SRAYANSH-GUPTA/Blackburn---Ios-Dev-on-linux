package cli

import (
	"context"
	"encoding/json"
	"flag"
	"math"
	"os"
	"path/filepath"
	"strings"

	"blackburn/internal/simenv"
)

func commaList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func (a *App) simPower(s *Session, args []string) error {
	op := args[0]
	dir, udid, bundle, value, file, action, service, locop, appearance, size, kind := ".", "", "", "", "", "", "", "", "", "", "data"
	devices, screens, spec, output := "", "", "", "screenshots"
	dry, asJSON, clear, clean, noClean := false, false, false, true, false
	lat, lon := math.NaN(), math.NaN()
	bar := simenv.StatusBarOptions{}
	f, err := pipelineParse("sim "+op, args[1:], func(f *flag.FlagSet) {
		f.StringVar(&dir, "dir", dir, "project")
		f.BoolVar(&asJSON, "json", false, "JSON output")
		if op != "screenshots" {
			f.StringVar(&udid, "udid", "", "simulator")
		}
		if op != "container" && op != "defaults" && op != "pbpaste" {
			f.BoolVar(&dry, "dry-run", false, "plan only")
		}
		switch op {
		case "open":
			f.StringVar(&value, "url", "", "URL")
		case "push":
			f.StringVar(&bundle, "bundle-id", "", "bundle ID")
			f.StringVar(&value, "payload", "", "JSON payload")
			f.StringVar(&file, "file", "", "payload file")
		case "privacy":
			f.StringVar(&bundle, "bundle-id", "", "bundle ID")
			f.StringVar(&action, "action", "", "grant|revoke|reset")
			f.StringVar(&service, "service", "", "service")
		case "location":
			f.StringVar(&locop, "op", "", "set|clear|gpx")
			f.Float64Var(&lat, "lat", lat, "latitude")
			f.Float64Var(&lon, "lon", lon, "longitude")
			f.StringVar(&file, "gpx", "", "GPX file")
		case "ui":
			f.StringVar(&appearance, "appearance", "", "light|dark")
			f.StringVar(&size, "content-size", "", "content size")
		case "statusbar":
			f.StringVar(&bar.Time, "time", "", "time")
			f.StringVar(&bar.DataNetwork, "data-network", "", "network")
			f.StringVar(&bar.WifiMode, "wifi-mode", "", "Wi-Fi mode")
			f.IntVar(&bar.WifiBars, "wifi-bars", 0, "Wi-Fi bars")
			f.StringVar(&bar.CellularMode, "cellular-mode", "", "cellular mode")
			f.IntVar(&bar.CellularBars, "cellular-bars", 0, "cellular bars")
			f.StringVar(&bar.BatteryState, "battery-state", "", "battery state")
			f.IntVar(&bar.BatteryLevel, "battery-level", 0, "battery level")
			f.BoolVar(&clear, "clear", false, "clear overrides")
		case "addmedia", "cert":
			f.StringVar(&file, "path", "", "file")
		case "container", "defaults":
			f.StringVar(&bundle, "bundle-id", "", "bundle ID")
			if op == "container" {
				f.StringVar(&kind, "kind", "data", "app|data|groups")
			}
		case "pbcopy":
			f.StringVar(&value, "text", "", "clipboard text")
		case "screenshots":
			f.StringVar(&bundle, "bundle-id", "", "bundle ID")
			f.StringVar(&devices, "devices", "", "comma-separated devices")
			f.StringVar(&screens, "screens", "", "JSON screen specs or comma-separated names")
			f.StringVar(&spec, "spec", "", "JSON spec file")
			f.StringVar(&output, "out", output, "output directory")
			f.BoolVar(&clean, "clean-statusbar", true, "clean status bar")
			f.BoolVar(&noClean, "no-clean-statusbar", false, "preserve status bar")
		}
	})
	if err != nil {
		return err
	}
	if f.NArg() > 0 {
		if f.NArg() != 1 {
			return fail("INVALID_ARGUMENT", "unexpected simulator arguments", 2)
		}
		switch op {
		case "location":
			if locop != "" {
				return fail("INVALID_ARGUMENT", "specify location operation once", 2)
			}
			locop = f.Arg(0)
		case "addmedia", "cert":
			if file != "" {
				return fail("INVALID_ARGUMENT", "specify file once", 2)
			}
			file = f.Arg(0)
		case "pbcopy":
			if f.Lookup("text").Value.String() != "" {
				return fail("INVALID_ARGUMENT", "specify text once", 2)
			}
			value = f.Arg(0)
		default:
			return fail("INVALID_ARGUMENT", "unexpected simulator arguments", 2)
		}
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	localPath := func(p string) string {
		if p != "" && !filepath.IsAbs(p) {
			return filepath.Join(dir, p)
		}
		return p
	}
	file = localPath(file)
	if s.Endpoint.Provider == "direct-ios" {
		return fail("CAPABILITY_UNSUPPORTED", "operation requires a macOS endpoint", 3)
	}
	if udid == "" && op != "screenshots" {
		udid, err = a.pipelineUDIDFor(s.Endpoint, "", dir)
		if err != nil {
			if !dry && op != "screenshots" {
				return err
			}
			udid = "booted"
		}
	}
	ctl := simenv.Controller{Run: simenv.Runner(a.Run), Env: a.Env}
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
	defer cancel()
	var v any
	switch op {
	case "open":
		v, err = ctl.OpenURL(ctx, s.Endpoint, udid, value, dry)
	case "push":
		if (value == "") == (file == "") {
			return fail("INVALID_ARGUMENT", "provide exactly one of --payload or --file", 2)
		}
		payload := []byte(value)
		if file != "" {
			payload, err = os.ReadFile(file)
			if err != nil {
				return err
			}
		}
		v, err = ctl.Push(ctx, s.Endpoint, udid, bundle, payload, dry)
	case "privacy":
		v, err = ctl.Privacy(ctx, s.Endpoint, udid, action, service, bundle, dry)
	case "location":
		v, err = ctl.Location(ctx, s.Endpoint, udid, locop, lat, lon, file, dry)
	case "ui":
		if appearance == "" && size == "" {
			return fail("INVALID_ARGUMENT", "provide --appearance or --content-size", 2)
		}
		// Validate both changes before applying either one.
		if appearance != "" {
			_, err = ctl.Appearance(ctx, s.Endpoint, udid, appearance, true)
			if err != nil {
				return fail("INVALID_ARGUMENT", err.Error(), 2)
			}
		}
		if size != "" {
			_, err = ctl.ContentSize(ctx, s.Endpoint, udid, size, true)
			if err != nil {
				return fail("INVALID_ARGUMENT", err.Error(), 2)
			}
		}
		results := []simenv.PlanResult{}
		if appearance != "" {
			p, e := ctl.Appearance(ctx, s.Endpoint, udid, appearance, dry)
			if e != nil {
				return e
			}
			results = append(results, p)
		}
		if size != "" {
			p, e := ctl.ContentSize(ctx, s.Endpoint, udid, size, dry)
			if e != nil {
				return e
			}
			results = append(results, p)
		}
		v = results
	case "statusbar":
		v, err = ctl.StatusBar(ctx, s.Endpoint, udid, bar, clear, dry)
	case "addmedia":
		if file == "" {
			return fail("INVALID_ARGUMENT", "--path is required", 2)
		}
		v, err = ctl.AddMedia(ctx, s.Endpoint, udid, file, dry)
	case "cert":
		if file == "" {
			return fail("INVALID_ARGUMENT", "--path is required", 2)
		}
		v, err = ctl.AddRootCert(ctx, s.Endpoint, udid, file, dry)
	case "container":
		v, err = ctl.AppContainer(ctx, s.Endpoint, udid, bundle, kind)
	case "defaults":
		v, err = ctl.ReadDefaults(ctx, s.Endpoint, udid, bundle)
	case "pbcopy":
		v, err = ctl.ClipboardCopy(ctx, s.Endpoint, udid, value, dry)
	case "pbpaste":
		v, err = ctl.ClipboardPaste(ctx, s.Endpoint, udid)
	case "screenshots":
		if (screens == "") == (spec == "") {
			return fail("INVALID_ARGUMENT", "provide exactly one of --screens or --spec", 2)
		}
		var ss []simenv.ScreenshotSpec
		if spec != "" {
			b, e := os.ReadFile(localPath(spec))
			if e != nil {
				return e
			}
			err = json.Unmarshal(b, &ss)
		} else if strings.HasPrefix(strings.TrimSpace(screens), "[") {
			err = json.Unmarshal([]byte(screens), &ss)
		} else {
			for _, name := range commaList(screens) {
				ss = append(ss, simenv.ScreenshotSpec{Name: name})
			}
		}
		if err != nil {
			return fail("INVALID_ARGUMENT", err.Error(), 2)
		}
		v, err = ctl.CaptureScreenshotSuite(ctx, s.Endpoint, simenv.ScreenshotSuiteOptions{Devices: commaList(devices), Screens: ss, BundleID: bundle, OutputDir: localPath(output), CleanStatusBar: clean && !noClean, DryRun: dry})
	}
	return a.pipelineResult(v, err, asJSON)
}
