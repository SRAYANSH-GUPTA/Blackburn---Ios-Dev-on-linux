package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"image"
	"image/png"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"blackburn/internal/asc"
	"blackburn/internal/config"
	"blackburn/internal/nativedx"
	"blackburn/internal/xcodefree"
)

func advancedFile(t *testing.T, dir, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0600); err != nil {
		t.Fatal(err)
	}
	return p
}
func advancedPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func advancedCert(t *testing.T) []byte {
	t.Helper()
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, e := x509.CreateCertificate(rand.Reader, cert, cert, &k.PublicKey, k)
	if e != nil {
		t.Fatal(e)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
func advancedRun(t *testing.T, a *App, args []string) {
	t.Helper()
	out := &strings.Builder{}
	a.Out = out
	a.Err = &strings.Builder{}
	if exit := a.Main(append(args, "--json")); exit != 0 {
		t.Fatalf("%v: exit %d: %v %s", args, exit, a.Err, out.String())
	}
	if !json.Valid([]byte(out.String())) {
		t.Fatalf("invalid JSON: %s", out)
	}
}
func TestAdvancedSimulatorCommands(t *testing.T) {
	dir := t.TempDir()
	advancedFile(t, dir, "media.png", advancedPNG(t))
	advancedFile(t, dir, "root.pem", advancedCert(t))
	advancedFile(t, dir, "push.json", []byte(`{"aps":{"alert":"hi"}}`))
	advancedFile(t, dir, "route.gpx", []byte(`<gpx><wpt lat="1" lon="2"/></gpx>`))
	advancedFile(t, dir, "screens.json", []byte(`[{"name":"home","appearance":"dark"}]`))
	cases := [][]string{
		{"open", "--url=demo://home"},
		{"push", "--bundle-id=com.demo.app", "--payload={\"aps\":{}}"},
		{"push", "--bundle-id=com.demo.app", "--file=push.json"},
		{"privacy", "--action=grant", "--service=camera", "--bundle-id=com.demo.app"},
		{"location", "set", "--lat=1", "--lon=-2"}, {"location", "--op=clear"}, {"location", "gpx", "--gpx=route.gpx"},
		{"ui", "--appearance=dark", "--content-size=large"},
		{"statusbar", "--time=12:34", "--data-network=wifi", "--wifi-mode=active", "--wifi-bars=2", "--cellular-mode=active", "--cellular-bars=2", "--battery-state=charging", "--battery-level=75"}, {"statusbar", "--clear"},
		{"addmedia", "media.png"}, {"cert", "root.pem"}, {"container", "--bundle-id=com.demo.app", "--kind=app"}, {"defaults", "--bundle-id=com.demo.app"},
		{"pbcopy", "hello ' world"}, {"pbpaste"},
		{"screenshots", "--screens=home,settings", "--devices=SIM-1", "--no-clean-statusbar", "--out=captures"},
		{"screenshots", "--spec=screens.json", "--clean-statusbar", "--devices=SIM-1", "--out=spec-captures"},
	}
	for _, args := range cases {
		for _, dry := range []bool{true, false} {
			if dry && (args[0] == "container" || args[0] == "defaults" || args[0] == "pbpaste") {
				continue
			}
			t.Run(strings.Join(args, " ")+map[bool]string{true: "/dry", false: "/run"}[dry], func(t *testing.T) {
				a, _, calls := testApp(t)
				a.Run = func(_ context.Context, argv, env []string) (string, error) {
					*calls = append(*calls, append([]string{}, argv...))
					if len(env) == 0 {
						t.Error("environment lost")
					}
					joined := strings.Join(argv, " ")
					if strings.Contains(joined, "'defaults'") {
						return `{"hello":"world"}`, nil
					}
					if argv[0] == "scp" && strings.Contains(argv[len(argv)-2], "screenshot-") {
						return "", os.WriteFile(argv[len(argv)-1], advancedPNG(t), 0600)
					}
					return "ok", nil
				}
				cmd := append([]string{"sim"}, args...)
				cmd = append(cmd, "--dir="+dir)
				if args[0] != "screenshots" {
					cmd = append(cmd, "--udid=SIM-1")
				}
				if dry {
					cmd = append(cmd, "--dry-run")
				}
				advancedRun(t, a, cmd)
				if dry && len(*calls) != 0 {
					t.Fatal("dry run invoked runner", *calls)
				}
				if !dry && len(*calls) == 0 {
					t.Fatal("runner not called")
				}
				if !dry {
					commands := ""
					for _, cmd := range *calls {
						commands += strings.Join(cmd, " ") + "\n"
					}
					want := map[string]string{"open": "openurl", "push": "push", "privacy": "privacy", "location": "location", "ui": "ui", "statusbar": "status_bar", "addmedia": "addmedia", "cert": "add-root-cert", "container": "get_app_container", "defaults": "defaults", "pbcopy": "pbcopy", "pbpaste": "pbpaste", "screenshots": "screenshot"}[args[0]]
					if !strings.Contains(commands, want) || !strings.Contains(commands, "SIM-1") {
						t.Fatal("incorrect simulator command", commands)
					}
				}
			})
		}
	}
}
func TestAdvancedSimulatorValidation(t *testing.T) {
	for _, args := range [][]string{
		{"open", "--url=no-scheme"}, {"push", "--bundle-id=app"}, {"push", "--payload={}", "--file=push.json"}, {"push", "--bundle-id=app", "--payload={}"},
		{"privacy", "--action=allow", "--service=camera"}, {"location", "set", "--lat=91", "--lon=0"}, {"location", "set", "--lat=1"}, {"location", "gpx", "--gpx=missing.gpx"}, {"location", "clear", "--op=set"},
		{"ui"}, {"ui", "--appearance=dark", "--content-size=huge"}, {"statusbar", "--battery-level=101"}, {"statusbar", "--time=99:99"},
		{"addmedia"}, {"cert"}, {"cert", "missing.pem"}, {"container", "--bundle-id=app", "--kind=bad"}, {"defaults", "--bundle-id="},
		{"pbcopy", "--unknown"}, {"pbpaste", "extra"}, {"screenshots"}, {"screenshots", "--screens=[]", "--spec=x"}, {"screenshots", "--screens=[bad"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			a, _, calls := testApp(t)
			a.Out = &strings.Builder{}
			cmd := append([]string{"sim"}, args...)
			if args[0] != "screenshots" {
				cmd = append(cmd, "--udid=SIM-1")
			}
			if args[0] != "container" && args[0] != "defaults" && args[0] != "pbpaste" {
				cmd = append(cmd, "--dry-run")
			}
			if a.Main(cmd) == 0 {
				t.Fatal("accepted invalid arguments")
			}
			if len(*calls) != 0 {
				t.Fatal("provider invoked", *calls)
			}
		})
	}
}
func TestAdvancedNativeDeveloperCommands(t *testing.T) {
	dir := nativeFixture(t)
	for _, args := range [][]string{{"lsp", "--scheme=Demo"}, {"lsp", "--write-bsp"}, {"debug", "--proxy"}, {"debug", "--pid=42"}, {"debug", "--launch", "--bundle-id=com.demo.app", "--udid=SIM-1"}, {"preview", "--once", "--udid=SIM-1", "--poll=10ms", "--debounce=20ms"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			a, _, calls := testApp(t)
			advancedRun(t, a, append(args, "--dir="+dir, "--dry-run"))
			if len(*calls) != 0 {
				t.Fatal(*calls)
			}
			if _, e := os.Stat(filepath.Join(dir, "buildServer.json")); !os.IsNotExist(e) {
				t.Fatal("dry run wrote BSP")
			}
		})
	}
	a, _, calls := testApp(t)
	advancedRun(t, a, []string{"lsp", "--dir=" + dir, "--scheme=Demo", "--write-bsp"})
	if len(*calls) != 0 {
		t.Fatal(*calls)
	}
	b, e := os.ReadFile(filepath.Join(dir, "buildServer.json"))
	if e != nil || !strings.Contains(string(b), "blackburnWorkspace") {
		t.Fatal(string(b), e)
	}
	a, _, calls = testApp(t)
	a.Run = func(_ context.Context, argv, env []string) (string, error) {
		*calls = append(*calls, argv)
		if strings.Contains(strings.Join(argv, " "), "printf") {
			return "/Users/test", nil
		}
		return "com.demo.app: 42\n", nil
	}
	advancedRun(t, a, []string{"debug", "--dir=" + dir, "--launch", "--bundle-id=com.demo.app", "--udid=SIM-1"})
	if !strings.Contains(strings.Join((*calls)[len(*calls)-1], " "), "--wait-for-debugger") {
		t.Fatal(*calls)
	}
	a, _, calls = testApp(t)
	a.Run = func(_ context.Context, argv, env []string) (string, error) {
		*calls = append(*calls, argv)
		if strings.Contains(strings.Join(argv, " "), "-showBuildSettings") {
			return `[{"buildSettings":{"TARGET_BUILD_DIR":"/build","WRAPPER_NAME":"Demo.app","PRODUCT_BUNDLE_IDENTIFIER":"com.demo.app"}}]`, nil
		}
		return "ok", nil
	}
	advancedRun(t, a, []string{"preview", "--once", "--dir=" + dir, "--udid=SIM-1"})
	joined := ""
	for _, cmd := range *calls {
		joined += strings.Join(cmd, " ")
	}
	if !strings.Contains(joined, "install") || !strings.Contains(joined, "launch") {
		t.Fatal(joined)
	}
	prevSettle := previewShotSettle
	previewShotSettle = 0
	t.Cleanup(func() { previewShotSettle = prevSettle })
	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-preview-png")
	shotFile := filepath.Join(t.TempDir(), "shot.png")
	a, _, calls = testApp(t)
	a.Run = func(_ context.Context, argv, env []string) (string, error) {
		*calls = append(*calls, argv)
		joinedArgv := strings.Join(argv, " ")
		if strings.Contains(joinedArgv, "-showBuildSettings") {
			return `[{"buildSettings":{"TARGET_BUILD_DIR":"/build","WRAPPER_NAME":"Demo.app","PRODUCT_BUNDLE_IDENTIFIER":"com.demo.app"}}]`, nil
		}
		if strings.Contains(joinedArgv, "screenshot --type=png") {
			return base64.StdEncoding.EncodeToString(pngBytes) + "\n", nil
		}
		return "ok", nil
	}
	advancedRun(t, a, []string{"preview", "--once", "--dir=" + dir, "--udid=SIM-1", "--shot-out=" + shotFile})
	gotPNG, err := os.ReadFile(shotFile)
	if err != nil || !bytes.Equal(gotPNG, pngBytes) {
		t.Fatalf("expected captured PNG %q, got %q err=%v", pngBytes, gotPNG, err)
	}
	a, _, _ = testApp(t)
	if a.Main([]string{"preview", "--dir=" + dir, "--shot-out=--bad"}) != 2 {
		t.Fatalf("expected invalid --shot-out exit code 2, stderr=%s", a.Err)
	}
}
func TestAdvancedDeveloperInvalidArgs(t *testing.T) {
	dir := nativeFixture(t)
	for _, args := range [][]string{{"lsp", "--wat"}, {"lsp", "extra"}, {"debug"}, {"debug", "--pid=-1"}, {"debug", "--launch"}, {"debug", "--launch", "--bundle-id=app", "--pid=1"}, {"preview", "--poll=0"}, {"preview", "--debounce=-1s"}, {"crash"}, {"crash", "bad"}, {"crash", "symbolicate"}, {"profile", "--duration=bad"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			a, _, calls := testApp(t)
			if a.Main(append(args, "--dir="+dir)) != 2 {
				t.Fatal(a.Err)
			}
			if len(*calls) != 0 {
				t.Fatal(*calls)
			}
		})
	}
}
func TestAdvancedDiagnostics(t *testing.T) {
	ips := advancedFile(t, t.TempDir(), "crash.ips", []byte(`{"app_name":"Demo","threads":[{"frames":[]}],"usedImages":[]}`))
	for _, args := range [][]string{{"crash", "list", "--app=Demo"}, {"crash", "list", "--dry-run"}, {"crash", "symbolicate", "--dir=" + filepath.Dir(ips), "--ips=crash.ips", "--dry-run"}, {"crash", "symbolicate", "--ips=remote:/tmp/crash.ips", "--dsym=/tmp/Demo.dSYM", "--dry-run"}, {"profile", "--udid=SIM-1", "--bundle-id=com.demo.app", "--template=allocations", "--duration=2", "--out=/tmp/demo.trace", "--dry-run"}, {"profile", "--udid=SIM-1", "--bundle-id=com.demo.app"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			a, _, calls := testApp(t)
			a.Run = func(_ context.Context, argv, env []string) (string, error) {
				*calls = append(*calls, argv)
				if strings.Contains(strings.Join(argv, " "), "xctrace export") {
					return `<trace-toc/>`, nil
				}
				return `[]`, nil
			}
			advancedRun(t, a, args)
			if strings.Contains(strings.Join(args, " "), "--dry-run") && len(*calls) != 0 {
				t.Fatal(*calls)
			}
		})
	}
	for _, args := range [][]string{{"profile", "--udid=SIM-1", "--bundle-id=app", "--template=bad"}, {"profile", "--udid=SIM-1", "--bundle-id=app", "--duration=301"}, {"crash", "symbolicate", "--ips=/missing/file"}} {
		a, _, calls := testApp(t)
		if a.Main(append(args, "--dry-run")) == 0 {
			t.Fatal(args)
		}
		if len(*calls) != 0 {
			t.Fatal(*calls)
		}
	}
}
func TestAdvancedProjectCommands(t *testing.T) {
	dir := nativeFixture(t)
	imagePath := advancedFile(t, t.TempDir(), "image.png", advancedPNG(t))
	cases := [][]string{
		{"target", "add", "--kind=framework", "--name=Library", "--bundle-id=com.demo.library"},
		{"asset", "color", "--name=Brand", "--light=#ffffff", "--dark=#000000"}, {"asset", "image", "--name=Photo", "--1x=" + imagePath, "--2x=" + imagePath, "--3x=" + imagePath, "--preserve-vector"}, {"asset", "list"},
		{"l10n", "init", "--source-lang=en"}, {"l10n", "set", "--key=hello", "--locale=fr", "--value=Bonjour", "--comment=Greeting"}, {"l10n", "list"}, {"l10n", "audit", "--locales=en,fr"},
		{"storekit", "init", "--name=Demo", "--products=[{\"ProductID\":\"demo.tip\",\"DisplayName\":\"Tip\",\"Type\":\"consumable\",\"Price\":\"1.99\"}]"},
		{"compliance", "audit"}, {"compliance", "generate-privacy"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args[:2], " "), func(t *testing.T) {
			a, _, calls := testApp(t)
			advancedRun(t, a, append(append([]string{"project"}, args...), "--dir="+dir))
			if len(*calls) != 0 {
				t.Fatal(*calls)
			}
		})
	}
	for _, args := range [][]string{{"target"}, {"target", "remove"}, {"target", "add", "--kind=bad", "--name=Bad"}, {"asset", "color", "--name=Bad", "--light=nothex"}, {"asset", "image", "--name=Bad"}, {"asset", "list", "extra"}, {"l10n", "set"}, {"l10n", "init", "--wat"}, {"storekit", "init", "--products=[bad"}, {"compliance", "unknown"}} {
		a, _, calls := testApp(t)
		if a.Main(append(append([]string{"project"}, args...), "--dir="+dir)) != 2 {
			t.Fatal(args, a.Err)
		}
		if len(*calls) != 0 {
			t.Fatal(*calls)
		}
	}
}
func advancedKMP(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	advancedFile(t, dir, "build.gradle.kts", []byte(`plugins { kotlin("multiplatform") }; kotlin { iosX64(); iosArm64(); iosSimulatorArm64() }`))
	if e := os.MkdirAll(filepath.Join(dir, "iosApp", "Demo.xcodeproj"), 0700); e != nil {
		t.Fatal(e)
	}
	return dir
}
func TestAdvancedEcosystem(t *testing.T) {
	dir := advancedKMP(t)
	ipa := advancedFile(t, dir, "Demo.ipa", []byte("test"))
	cases := [][]string{{"kmp", "info"}, {"kmp", "build", "--config=Release", "--framework=kmp", "--scheme=Demo", "--dry-run"}, {"kmp", "run", "--udid=SIM-1", "--dry-run"}, {"kmp", "run", "--udid=SIM-1"}, {"device", "list"}, {"device", "list", "--dry-run"}, {"device", "install", "--device=DEVICE-1", "--artifact=" + ipa, "--dry-run"}, {"device", "install", "--device=DEVICE-1", "--artifact=" + ipa}, {"device", "run", "--device=DEVICE-1", "--bundle-id=com.demo.app", "--dry-run"}, {"device", "run", "--device=DEVICE-1", "--bundle-id=com.demo.app"}, {"ci", "init", "--provider=github-actions", "--framework=native", "--branch=develop", "--track=testflight"}, {"ci", "init", "--provider=gitlab-ci", "--framework=native", "--force"}}
	for _, args := range cases {
		t.Run(strings.Join(args[:2], " "), func(t *testing.T) {
			a, _, calls := testApp(t)
			a.Run = func(_ context.Context, argv, env []string) (string, error) {
				*calls = append(*calls, argv)
				return `{"result":{"devices":[{"identifier":"DEVICE-1"}]}}`, nil
			}
			advancedRun(t, a, append(args, "--dir="+dir))
			if strings.Contains(strings.Join(args, " "), "--dry-run") && len(*calls) != 0 {
				t.Fatal(*calls)
			}
		})
	}
	for _, args := range [][]string{{"kmp"}, {"kmp", "bad"}, {"kmp", "build", "--framework=flutter"}, {"kmp", "build", "--config=bad", "--dry-run"}, {"device", "bad"}, {"device", "install"}, {"device", "run", "--device="}, {"ci", "init", "--provider=bad"}, {"ci", "bad"}} {
		a, _, calls := testApp(t)
		if a.Main(append(args, "--dir="+dir)) == 0 {
			t.Fatal(args)
		}
		if len(*calls) != 0 {
			t.Fatal(*calls)
		}
	}
}

type advancedTransport func(*http.Request) (*http.Response, error)

func (f advancedTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestAdvancedASCRelease(t *testing.T) {
	pngPath := advancedFile(t, t.TempDir(), "screenshot.png", advancedPNG(t))
	key := pipelineKey(t)
	for _, args := range [][]string{
		{"metadata", "--app-id=APP", "--version=1.0", "--release-type=MANUAL", "--build-id=BUILD", "--locale=en-US", "--whats-new=New", "--description=Description", "--keywords=demo", "--promo=Promo", "--support-url=https://example.com/support", "--marketing-url=https://example.com"},
		{"screenshots", "--localization-id=LOC", "--display-type=APP_IPHONE_67", "--files=" + pngPath},
		{"screenshots", "--localization-id=LOC", "--display-type=APP_IPHONE_67", "--dir=" + filepath.Dir(pngPath)},
		{"groups", "--list", "--app-id=APP"}, {"groups", "--add", "--group-id=GROUP", "--build-id=BUILD"}, {"submit", "--app-id=APP", "--version-id=VERSION"},
	} {
		t.Run(args[0], func(t *testing.T) {
			a, _, calls := testApp(t)
			a.Env = append(a.Env, "ASC_KEY_ID=KEY", "ASC_ISSUER_ID=ISSUER", "ASC_KEY_PATH="+key)
			requests := []string{}
			a.NewASC = func(creds asc.Credentials) *asc.Client {
				return &asc.Client{Creds: creds, HTTP: &http.Client{Transport: advancedTransport(func(r *http.Request) (*http.Response, error) {
					requests = append(requests, r.Method+" "+r.URL.Path)
					body := `{"data":{"id":"VERSION","attributes":{}}}`
					switch {
					case r.URL.Host == "upload.example":
						body = `{}`
					case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "betaGroups"):
						body = `{"data":[{"id":"GROUP","attributes":{"name":"Testers"}}]}`
					case r.Method == "GET":
						body = `{"data":[]}`
					case r.URL.Path == "/v1/appScreenshotSets":
						body = `{"data":{"id":"SET"}}`
					case r.Method == "POST" && r.URL.Path == "/v1/appScreenshots":
						body = `{"data":{"id":"SHOT","attributes":{"uploadOperations":[{"method":"PUT","url":"https://upload.example/chunk","offset":0,"length":8}]}}}`
					}
					return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
				})}}
			}
			advancedRun(t, a, append([]string{"deploy"}, args...))
			if len(requests) == 0 || len(*calls) != 0 {
				t.Fatal(requests, *calls)
			}
		})
	}
	for _, args := range [][]string{{"metadata"}, {"metadata", "--app-id=A", "--version=1", "--release-type=bad"}, {"metadata", "--app-id=A", "--version=1", "--description=no-locale"}, {"screenshots", "--localization-id=L", "--display-type=D"}, {"screenshots", "--localization-id=L", "--display-type=D", "--files=x", "--dir=x"}, {"groups"}, {"groups", "--list", "--add"}, {"groups", "--add", "--group-id=G"}, {"submit", "--app-id=A"}, {"submit", "--wat"}} {
		a, _, calls := testApp(t)
		if a.Main(append([]string{"deploy"}, args...)) != 2 {
			t.Fatal(args, a.Err)
		}
		if len(*calls) != 0 {
			t.Fatal(*calls)
		}
	}
}
func TestAdvancedRunnerFailureAndLease(t *testing.T) {
	a, _, _ := testApp(t)
	c := config.Defaults()
	if e := a.save(Session{Endpoint: c.Endpoints["local"], Stage: "SIM_READY", Device: "LEASED-1"}); e != nil {
		t.Fatal(e)
	}
	seen := ""
	a.Run = func(_ context.Context, args, env []string) (string, error) {
		seen = strings.Join(args, " ")
		return "", errors.New("guest unavailable")
	}
	if a.Main([]string{"sim", "open", "--url=demo://home"}) == 0 || !strings.Contains(seen, "LEASED-1") {
		t.Fatal(a.Err, seen)
	}
	a, _, calls := testApp(t)
	if a.Main([]string{"sim", "open", "--url=demo://home"}) != 3 || len(*calls) != 0 {
		t.Fatal(a.Err, *calls)
	}
}

// The helper is a framed protocol peer over pipes, never a socket or guest process.
func TestAdvancedProtocolHelper(t *testing.T) {
	if os.Getenv("BLACKBURN_PROTOCOL_HELPER") != "1" {
		return
	}
	b, e := nativedx.ReadFrame(bufio.NewReader(os.Stdin))
	if e != nil {
		os.Exit(2)
	}
	if e = nativedx.WriteFrame(os.Stdout, b); e != nil {
		os.Exit(3)
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}
func TestAdvancedProtocolProxy(t *testing.T) {
	for _, dap := range []bool{false, true} {
		t.Run(map[bool]string{true: "dap", false: "lsp"}[dap], func(t *testing.T) {
			a, _, _ := testApp(t)
			a.Env = append(a.Env, "BLACKBURN_PROTOCOL_HELPER=1")
			input, inputWriter := io.Pipe()
			outputReader, output := io.Pipe()
			a.In = input
			a.Out = output
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- a.proxyGuest(ctx, []string{os.Args[0], "-test.run=^TestAdvancedProtocolHelper$"}, "/local", "/remote", dap)
				output.Close()
			}()
			payload := []byte(`{"path":"/local/file.swift","uri":"file:///local/file.swift"}`)
			if e := nativedx.WriteFrame(inputWriter, payload); e != nil {
				t.Fatal(e)
			}
			b, e := nativedx.ReadFrame(bufio.NewReader(outputReader))
			if e != nil {
				t.Fatal(e)
			}
			if !bytes.Contains(b, []byte("/local/file.swift")) {
				t.Fatal(string(b))
			}
			inputWriter.Close()
			if e = <-done; e != nil {
				t.Fatal(e)
			}
			outputReader.Close()
		})
	}
}

func TestLongTimeoutDefaultsAndOverrides(t *testing.T) {
	a, _, _ := testApp(t)
	a.Timeout = time.Second
	if got := a.longTimeout(); got != time.Second {
		t.Fatalf("expected fast test timeout to be preserved, got %v", got)
	}
	a.Timeout = 180 * time.Second
	if got := a.longTimeout(); got != 20*time.Minute {
		t.Fatalf("expected 20m default long timeout, got %v", got)
	}
	a.Env = append(a.Env, "BLACKBURN_TIMEOUT=45m")
	if got := a.longTimeout(); got != 45*time.Minute {
		t.Fatalf("expected BLACKBURN_TIMEOUT override 45m, got %v", got)
	}
}

func TestPreviewHotReloadFlagsDryRun(t *testing.T) {
	dir := nativeFixture(t)
	for _, flag := range []string{"--hot-reload=false", "--hot-reload=true"} {
		a, _, calls := testApp(t)
		advancedRun(t, a, []string{"preview", flag, "--once", "--dry-run", "--dir=" + dir, "--udid=SIM-1"})
		if len(*calls) != 0 {
			t.Fatal(*calls)
		}
	}
}

func TestPreviewSessionHotReloadTransitions(t *testing.T) {
	dir := nativeFixture(t)
	a, _, calls := testApp(t)
	compileError, failInjection, failInstall := false, false, false
	a.Run = func(_ context.Context, args, _ []string) (string, error) {
		*calls = append(*calls, args)
		command := args[len(args)-1]
		switch {
		case strings.Contains(command, "printf '%s' \"$HOME\""):
			return "/Users/test", nil
		case strings.Contains(command, "'ensure-runtime'"):
			return `{"ok":true}`, nil
		case strings.Contains(command, "'extract-index'"):
			if !strings.Contains(command, "/Users/test/.blackburn/workspaces/") {
				t.Errorf("wrong workspace: %s", command)
			}
			return `{"ok":true,"files_indexed":3}`, nil
		case strings.Contains(command, "'recompile'"):
			if compileError {
				return `{"ok":false,"compile_error":true,"error":"syntax error"}`, nil
			}
			if failInjection {
				return `{"ok":false,"fallback_reason":"ack_timeout_or_runtime_error"}`, nil
			}
			return `{"ok":true,"rebound_symbols":5}`, nil
		case strings.Contains(command, "-showBuildSettings"):
			return `[{"buildSettings":{"TARGET_BUILD_DIR":"/build","WRAPPER_NAME":"Demo.app","PRODUCT_BUNDLE_IDENTIFIER":"com.example.Demo"}}]`, nil
		case strings.Contains(command, "'install'") && failInstall:
			failInstall = false
			return "", errors.New("stale cached install")
		}
		return "", nil
	}
	session, err := newPreviewSession(a, dir, config.Endpoint{SSH: "blackburn", Architecture: "x86_64"}, xcodefree.BuildOptions{UDID: "SIM"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(session.guestHotReloadDir, "/private/tmp/blackburn-hr-") {
		t.Fatal(session.guestHotReloadDir)
	}
	ctx := context.Background()
	result := session.build(ctx, []string{"initial"})
	if result.Err != nil || result.Mode != "rebuild" || !session.hotReloadReady {
		t.Fatal(result, session.hotReloadReady)
	}
	count := func(needle string) int {
		n := 0
		for _, args := range *calls {
			if strings.Contains(strings.Join(args, " "), needle) {
				n++
			}
		}
		return n
	}
	if count("'xcodegen'") != 1 || count("-showBuildSettings") != 1 || count("'bootstatus'") != 1 {
		t.Fatal(*calls)
	}
	source := filepath.Join(dir, "Sources/ContentView.swift")
	b, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	edit := func(old, new string) {
		t.Helper()
		b = []byte(strings.Replace(string(b), old, new, 1))
		if err := os.WriteFile(source, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	edit("Hello,", "Updated,")
	result = session.build(ctx, []string{"Sources/ContentView.swift"})
	if result.Err != nil || result.Mode != "hot-reload" || result.ReboundSymbols != 5 {
		t.Fatal(result)
	}
	if count("'xcodegen'") != 1 || count("-showBuildSettings") != 1 || count("'bootstatus'") != 1 {
		t.Fatal("hot reload rebuilt", *calls)
	}
	compileError = true
	edit("Updated,", "Broken,")
	before := count("'xcodebuild'")
	result = session.build(ctx, []string{"Sources/ContentView.swift"})
	if result.Err == nil || !strings.Contains(result.Err.Error(), "syntax error") || count("'xcodebuild'") != before {
		t.Fatal(result)
	}
	compileError = false
	failInjection = true
	result = session.build(ctx, []string{"Sources/ContentView.swift"})
	if result.Err != nil || result.Mode != "rebuild" || result.FallbackReason != "ack_timeout_or_runtime_error" {
		t.Fatal(result)
	}
	if count("'xcodegen'") != 1 || count("-showBuildSettings") != 1 || count("'bootstatus'") != 1 {
		t.Fatal("lost Tier 1 caches", *calls)
	}
	failInjection = false
	edit("struct ContentView: View", "struct ContentView: View, Equatable")
	result = session.build(ctx, []string{"Sources/ContentView.swift"})
	if result.Err != nil || result.Mode != "rebuild" || result.FallbackReason != "type_declaration_changed" {
		t.Fatal(result)
	}
	failInstall = true
	result = session.runRebuild(ctx, nil, "")
	if result.Err != nil || count("'xcodegen'") != 2 || count("-showBuildSettings") != 2 || count("'bootstatus'") != 2 {
		t.Fatal(result, *calls)
	}
	session.close()
	if count("-O exit") != 1 {
		t.Fatal("no control master cleanup", *calls)
	}
}

func TestPreviewRuntimeFailureDegrades(t *testing.T) {
	dir := nativeFixture(t)
	a, _, calls := testApp(t)
	a.Run = func(_ context.Context, args, _ []string) (string, error) {
		*calls = append(*calls, args)
		if strings.Contains(strings.Join(args, " "), "-showBuildSettings") {
			return `[{"buildSettings":{"TARGET_BUILD_DIR":"/build","WRAPPER_NAME":"Demo.app","PRODUCT_BUNDLE_IDENTIFIER":"com.demo.app"}}]`, nil
		}
		return "ok", nil
	}
	s, err := newPreviewSession(a, dir, config.Endpoint{SSH: "blackburn"}, xcodefree.BuildOptions{UDID: "SIM"}, true)
	if err != nil {
		t.Fatal(err)
	}
	result := s.build(context.Background(), nil)
	if result.Err != nil || result.Mode != "rebuild" || result.FallbackReason != "runtime_unavailable" || s.hotReloadReady {
		t.Fatal(result)
	}
	for _, args := range *calls {
		if strings.Contains(strings.Join(args, " "), "DYLD_INSERT_LIBRARIES") {
			t.Fatal("injected unavailable runtime")
		}
	}
}

func TestPreviewSessionNestedWorkspace(t *testing.T) {
	dir := nativeFixture(t)
	a, _, _ := testApp(t)
	s, err := newPreviewSession(a, filepath.Dir(dir), config.Endpoint{SSH: "blackburn"}, xcodefree.BuildOptions{}, false)
	if err != nil || s.dir != dir {
		t.Fatal(s, err)
	}
	ws, err := xcodefree.WorkspacePath(filepath.Dir(dir))
	if err != nil || ws != s.workspace {
		t.Fatal(ws, s.workspace, err)
	}
	bundle := filepath.Join(t.TempDir(), "Wrapper", "App.swiftpm")
	advancedFile(t, bundle, "Package.swift", []byte("import PackageDescription\nlet package = Package(name: \"App\")"))
	s, err = newPreviewSession(a, filepath.Dir(bundle), config.Endpoint{SSH: "blackburn"}, xcodefree.BuildOptions{}, false)
	if err != nil || s.dir != bundle || !strings.HasSuffix(s.workspace, "/App.swiftpm") {
		t.Fatal(s, err)
	}
}
