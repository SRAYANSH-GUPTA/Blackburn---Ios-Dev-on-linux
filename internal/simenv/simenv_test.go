package simenv

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"image"
	"image/png"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"blackburn/internal/config"
)

var testEP = config.Endpoint{Provider: "blackburn", SSH: "blackburn", Architecture: "x86_64"}

func fixture(t *testing.T, name, contents string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if e := os.WriteFile(p, []byte(contents), 0600); e != nil {
		t.Fatal(e)
	}
	return p
}
func certificate(t *testing.T) string {
	t.Helper()
	key, e := rsa.GenerateKey(rand.Reader, 1024)
	if e != nil {
		t.Fatal(e)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, e := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	return fixture(t, "root.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
}
func TestValidation(t *testing.T) {
	c := Controller{Run: func(context.Context, []string, []string) (string, error) {
		t.Fatal("invalid input executed")
		return "", nil
	}}
	ctx := context.Background()
	for _, payload := range []string{`no`, `[]`, `null`, `{}`, `{"aps":null}`, `{"aps":[]}`} {
		if _, e := c.Push(ctx, testEP, "booted", "app", []byte(payload), false); e == nil {
			t.Errorf("accepted payload %s", payload)
		}
	}
	checks := []func() (PlanResult, error){
		func() (PlanResult, error) { return c.Location(ctx, testEP, "booted", "set", 91, 0, "", false) },
		func() (PlanResult, error) { return c.Location(ctx, testEP, "booted", "set", 0, 181, "", false) },
		func() (PlanResult, error) { return c.Location(ctx, testEP, "booted", "set", math.NaN(), 0, "", false) },
		func() (PlanResult, error) { return c.Location(ctx, testEP, "booted", "set", 0, math.Inf(1), "", false) },
		func() (PlanResult, error) {
			return c.Location(ctx, testEP, "booted", "gpx", 0, 0, fixture(t, "bad.gpx", `<gpx><wpt lat="1" lon="2"></gpx>`), false)
		},
		func() (PlanResult, error) {
			return c.Location(ctx, testEP, "booted", "gpx", 0, 0, fixture(t, "empty.gpx", `<gpx/>`), false)
		},
		func() (PlanResult, error) { return c.Privacy(ctx, testEP, "booted", "grant", "invalid", "app", false) },
		func() (PlanResult, error) { return c.Privacy(ctx, testEP, "booted", "grant", "camera", "", false) },
		func() (PlanResult, error) {
			return c.AddRootCert(ctx, testEP, "booted", fixture(t, "bad.pem", "bad"), false)
		},
		func() (PlanResult, error) {
			return c.AddRootCert(ctx, testEP, "booted", fixture(t, "bad.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("bad")}))), false)
		},
		func() (PlanResult, error) { return c.Appearance(ctx, testEP, "booted", "night", false) },
		func() (PlanResult, error) { return c.ContentSize(ctx, testEP, "booted", "huge", false) },
		func() (PlanResult, error) { return c.OpenURL(ctx, testEP, "booted", "/relative", false) },
		func() (PlanResult, error) { return c.OpenURL(ctx, testEP, "booted", "app://bad\nurl", false) },
		func() (PlanResult, error) {
			return c.StatusBar(ctx, testEP, "booted", StatusBarOptions{BatteryLevel: 101}, false, false)
		},
		func() (PlanResult, error) { return c.AddMedia(ctx, testEP, "booted", t.TempDir(), false) },
	}
	for i, f := range checks {
		if _, e := f(); e == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	for _, ssh := range []string{"", "-oProxyCommand=bad", "bad host", "bad\x00host", "bad\vhost"} {
		if _, e := c.ClipboardPaste(ctx, config.Endpoint{SSH: ssh}, "booted"); e == nil {
			t.Errorf("accepted SSH %q", ssh)
		}
	}
	for _, udid := range []string{"", "-bad", "a b", "a;whoami", "a\x00b"} {
		if _, e := c.ClipboardPaste(ctx, testEP, udid); e == nil {
			t.Errorf("accepted UDID %q", udid)
		}
	}
}
func TestDryRun(t *testing.T) {
	c := Controller{Run: func(context.Context, []string, []string) (string, error) { t.Fatal("dry run executed"); return "", nil }}
	ctx := context.Background()
	gpx := fixture(t, "route.gpx", `<gpx><wpt lat="1" lon="2"/></gpx>`)
	cert := certificate(t)
	media := fixture(t, "photo.png", "image")
	checks := []func() (PlanResult, error){
		func() (PlanResult, error) {
			return c.Push(ctx, testEP, "booted", "app", []byte(`{"aps":{},"x":"';$(touch bad)"}`), true)
		},
		func() (PlanResult, error) { return c.OpenURL(ctx, testEP, "booted", "app://screen?name='$(bad)", true) },
		func() (PlanResult, error) { return c.Privacy(ctx, testEP, "booted", "grant", "camera", "app", true) },
		func() (PlanResult, error) { return c.Privacy(ctx, testEP, "booted", "reset", "all", "", true) },
		func() (PlanResult, error) { return c.Location(ctx, testEP, "booted", "set", -90, 180, "", true) },
		func() (PlanResult, error) { return c.Location(ctx, testEP, "booted", "clear", 0, 0, "", true) },
		func() (PlanResult, error) { return c.Location(ctx, testEP, "booted", "gpx", 0, 0, gpx, true) },
		func() (PlanResult, error) { return c.Appearance(ctx, testEP, "booted", "dark", true) },
		func() (PlanResult, error) { return c.ContentSize(ctx, testEP, "booted", "accessibility-large", true) },
		func() (PlanResult, error) { return c.StatusBar(ctx, testEP, "booted", StatusBarOptions{}, false, true) },
		func() (PlanResult, error) { return c.StatusBar(ctx, testEP, "booted", StatusBarOptions{}, true, true) },
		func() (PlanResult, error) { return c.AddMedia(ctx, testEP, "booted", media, true) },
		func() (PlanResult, error) { return c.AddRootCert(ctx, testEP, "booted", cert, true) },
		func() (PlanResult, error) { return c.ClipboardCopy(ctx, testEP, "booted", "hello\n'$(bad)", true) },
	}
	for i, f := range checks {
		p, e := f()
		if e != nil {
			t.Fatalf("case %d: %v", i, e)
		}
		if !p.DryRun || p.SchemaVersion != 1 || len(p.Commands) == 0 {
			t.Fatalf("case %d: %#v", i, p)
		}
	}
	out := filepath.Join(t.TempDir(), "unwritten")
	m, e := c.CaptureScreenshotSuite(ctx, testEP, ScreenshotSuiteOptions{Devices: []string{"6.9"}, Screens: []ScreenshotSpec{{Name: "home", DeepLink: "app://home", Appearance: "dark", ContentSize: "large"}}, OutputDir: out, CleanStatusBar: true, DryRun: true})
	if e != nil {
		t.Fatal(e)
	}
	if len(m.Screenshots) != 1 || len(m.Commands) != 9 {
		t.Fatalf("incomplete plan: %+v", m)
	}
	if _, e = os.Stat(out); !os.IsNotExist(e) {
		t.Fatalf("dry run wrote directory: %v", e)
	}
}
func TestRunner(t *testing.T) {
	ctx := context.Background()
	var cmds [][]string
	env := []string{"TEST=1"}
	c := Controller{Env: env, Run: func(_ context.Context, args, gotEnv []string) (string, error) {
		if !reflect.DeepEqual(gotEnv, env) {
			t.Fatal("environment not forwarded")
		}
		cmds = append(cmds, args)
		s := args[len(args)-1]
		switch {
		case strings.Contains(s, "get_app_container"):
			return "/path/to/container\n", nil
		case strings.Contains(s, "defaults"):
			return `{"enabled":true,"count":2}`, nil
		}
		return "ok", nil
	}}
	p, e := c.ReadDefaults(ctx, testEP, "booted", "app")
	if e != nil || p.Value.(map[string]any)["enabled"] != true {
		t.Fatalf("defaults: %+v %v", p, e)
	}
	p, e = c.AppContainer(ctx, testEP, "booted", "app", "data")
	if e != nil || p.Value != "/path/to/container" {
		t.Fatalf("container: %+v %v", p, e)
	}
	if _, e = c.ClipboardCopy(ctx, testEP, "booted", "hello", false); e != nil {
		t.Fatal(e)
	}
	if _, e = c.ClipboardPaste(ctx, testEP, "booted"); e != nil {
		t.Fatal(e)
	}
	gpx := fixture(t, "route.gpx", `<gpx><wpt lat="1.5" lon="-2"/><trk><trkseg><trkpt lat="3" lon="4"/></trkseg></trk><rte><rtept lat="-5" lon="6"/></rte></gpx>`)
	p, e = c.Location(ctx, testEP, "booted", "gpx", 0, 0, gpx, false)
	if e != nil {
		t.Fatal(e)
	}
	s := p.Commands[0][len(p.Commands[0])-1]
	for _, want := range []string{"'start'", "'1.5,-2'", "'3,4'", "'-5,6'"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
	p, e = c.StatusBar(ctx, testEP, "booted", StatusBarOptions{}, false, false)
	if e != nil {
		t.Fatal(e)
	}
	s = p.Commands[0][len(p.Commands[0])-1]
	for _, want := range []string{"'9:41'", "'--wifiBars' '3'", "'--cellularBars' '4'", "'--batteryLevel' '100'"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing default %s", want)
		}
	}
	if len(cmds) < 6 {
		t.Fatal("missing executions")
	}
}
func TestScreenshotSuite(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{true: "failure", false: "success"}[fail], func(t *testing.T) {
			var cmds [][]string
			sentinel := errors.New("capture failed")
			c := Controller{Run: func(_ context.Context, args, env []string) (string, error) {
				cmds = append(cmds, args)
				s := args[len(args)-1]
				if strings.Contains(s, "'list' 'devices'") {
					return `{"devices":{"runtime":[{"name":"iPhone 16 Pro Max","udid":"test-udid","state":"Booted","isAvailable":true}]}}`, nil
				}
				if fail && strings.Contains(s, "'screenshot'") {
					return "", sentinel
				}
				if args[0] == "scp" {
					f, e := os.Create(s)
					if e != nil {
						return "", e
					}
					e = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 2, 2)))
					ce := f.Close()
					if e != nil {
						return "", e
					}
					return "", ce
				}
				return "", nil
			}}
			out := filepath.Join(t.TempDir(), "screens")
			m, e := c.CaptureScreenshotSuite(context.Background(), testEP, ScreenshotSuiteOptions{Devices: []string{"6.9"}, Screens: []ScreenshotSpec{{Name: "home"}}, OutputDir: out, CleanStatusBar: true})
			if fail {
				if !errors.Is(e, sentinel) {
					t.Fatalf("got %v", e)
				}
			} else {
				if e != nil {
					t.Fatal(e)
				}
				b, e := os.ReadFile(m.ManifestPath)
				if e != nil {
					t.Fatal(e)
				}
				var saved ScreenshotManifest
				if e = json.Unmarshal(b, &saved); e != nil {
					t.Fatal(e)
				}
				if len(saved.Screenshots) != 1 || saved.Screenshots[0].UDID != "test-udid" {
					t.Fatalf("bad manifest: %+v", saved)
				}
			}
			last := cmds[len(cmds)-1]
			if !strings.Contains(last[len(last)-1], "'status_bar' 'test-udid' 'clear'") {
				t.Fatal("status bar not cleared", cmds)
			}
		})
	}
}

func TestTransferCleanup(t *testing.T) {
	ctx := context.Background()
	for _, fail := range []bool{false, true} {
		var commands [][]string
		c := Controller{Run: func(_ context.Context, args, env []string) (string, error) {
			commands = append(commands, args)
			if fail && args[0] == "scp" {
				return "", errors.New("transfer failed")
			}
			return "", nil
		}}
		_, e := c.AddMedia(ctx, testEP, "booted", fixture(t, "photo.png", "image"), false)
		if (e != nil) != fail {
			t.Fatalf("unexpected media result: %v", e)
		}
		last := commands[len(commands)-1]
		if !strings.HasPrefix(last[len(last)-1], "rm -rf ") {
			t.Fatal("missing media cleanup")
		}
	}
	c := Controller{Run: func(_ context.Context, args, env []string) (string, error) {
		s := args[len(args)-1]
		for _, want := range []string{"umask 077", "chmod 600", "trap ", "add-root-cert"} {
			if !strings.Contains(s, want) {
				t.Fatalf("certificate missing %q: %s", want, s)
			}
		}
		return "", nil
	}}
	if _, e := c.AddRootCert(ctx, testEP, "booted", certificate(t), false); e != nil {
		t.Fatal(e)
	}
}
func TestMalformedDefaultsAndGPX(t *testing.T) {
	for _, raw := range []string{`garbage`, `[]`, `null`} {
		c := Controller{Run: func(context.Context, []string, []string) (string, error) { return raw, nil }}
		if _, e := c.ReadDefaults(context.Background(), testEP, "booted", "app"); e == nil {
			t.Errorf("accepted defaults %s", raw)
		}
	}
	for _, raw := range []string{`<gpx><wpt lat="NaN" lon="2"/></gpx>`, `<gpx><wpt lat="1"/></gpx>`, `<gpx><wpt lat="1" lon="2"/></gpx><gpx/>`, `<wpt lat="1" lon="2"/>`} {
		if _, e := gpxPoints(fixture(t, "bad.gpx", raw)); e == nil {
			t.Errorf("accepted GPX %s", raw)
		}
	}
	if _, e := resolveDevice(`{"devices":{}}`, "6.9"); e == nil {
		t.Fatal("accepted missing device")
	}
	if _, e := resolveDevice(`not json`, "6.9"); e == nil {
		t.Fatal("accepted invalid device list")
	}
}
