package asc

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"blackburn/internal/config"
)

func testKey(t *testing.T) (Credentials, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "AuthKey_KEY123.p8")
	if err = os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	return Credentials{KeyID: "KEY123", IssuerID: "issuer", KeyPath: p, TeamID: "TEAM"}, key
}
func TestJWT(t *testing.T) {
	c, key := testKey(t)
	now := time.Unix(1700000000, 0)
	token, err := SignJWT(c.KeyID, c.IssuerID, key, now)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatal(token)
	}
	decode := func(s string) []byte {
		b, e := base64.RawURLEncoding.DecodeString(s)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	var header map[string]string
	if err = json.Unmarshal(decode(parts[0]), &header); err != nil {
		t.Fatal(err)
	}
	if header["alg"] != "ES256" || header["kid"] != c.KeyID || header["typ"] != "JWT" {
		t.Fatal(header)
	}
	var claims map[string]any
	if err = json.Unmarshal(decode(parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	if claims["iss"] != c.IssuerID || claims["aud"] != "appstoreconnect-v1" || claims["iat"] != float64(now.Unix()) || claims["exp"] != float64(now.Add(15*time.Minute).Unix()) {
		t.Fatal(claims)
	}
	sig := decode(parts[2])
	if len(sig) != 64 {
		t.Fatalf("signature is %d bytes", len(sig))
	}
	hash := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(&key.PublicKey, hash[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("invalid ES256 signature")
	}
	if _, err = SignJWT("", "issuer", key, now); err == nil {
		t.Fatal("missing ID accepted")
	}
	if _, err = SignJWT("key", "issuer", nil, now); err == nil {
		t.Fatal("nil key accepted")
	}
	for _, curve := range []elliptic.Curve{elliptic.P384(), elliptic.P521()} {
		k, e := ecdsa.GenerateKey(curve, rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		der, e := x509.MarshalPKCS8PrivateKey(k)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = ParseP8PrivateKey(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})); e == nil {
			t.Fatal("non-P256 accepted")
		}
	}
	rsaKey, e := rsa.GenerateKey(rand.Reader, 1024)
	if e != nil {
		t.Fatal(e)
	}
	der, e := x509.MarshalPKCS8PrivateKey(rsaKey)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = ParseP8PrivateKey(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})); e == nil {
		t.Fatal("RSA accepted")
	}
	for _, b := range [][]byte{nil, []byte("secret invalid key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: []byte("bad")})} {
		if _, e = ParseP8PrivateKey(b); e == nil {
			t.Fatal("invalid key accepted")
		}
	}
}
func TestCredentials(t *testing.T) {
	c, _ := testKey(t)
	p := filepath.Join(t.TempDir(), "config", "asc.toml")
	if err := SaveCreds(p, c); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("mode: %v %v", st, err)
	}
	loaded, err := LoadCreds(p, nil)
	if err != nil || loaded != c {
		t.Fatalf("load: %+v %v", loaded, err)
	}
	loaded, err = LoadCreds(p, []string{"ASC_KEY_ID=other", "ASC_ISSUER_ID=issuer2", "ASC_KEY_PATH=/elsewhere/key.p8", "APPLE_TEAM_ID=TEAM2"})
	if err != nil || loaded.KeyID != "other" || loaded.IssuerID != "issuer2" || loaded.KeyPath != "/elsewhere/key.p8" || loaded.TeamID != "TEAM2" {
		t.Fatalf("overrides: %+v %v", loaded, err)
	}
	original, _ := os.ReadFile(p)
	if err = os.WriteFile(c.KeyPath, []byte("private-invalid-payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = SaveCreds(p, c); err == nil || strings.Contains(err.Error(), "private-invalid-payload") {
		t.Fatal("invalid key accepted or disclosed", err)
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(original, after) {
		t.Fatal("invalid save destroyed credentials")
	}
	c.KeyPath = t.TempDir()
	if err = SaveCreds(p, c); err == nil {
		t.Fatal("directory accepted as private key")
	}
	t.Setenv("BLACKBURN_ASC_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if DefaultCredsPath() != filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "blackburn", "asc.toml") {
		t.Fatal(DefaultCredsPath())
	}
	t.Setenv("BLACKBURN_ASC_CONFIG", "/custom/asc.toml")
	if DefaultCredsPath() != "/custom/asc.toml" {
		t.Fatal(DefaultCredsPath())
	}
	loaded, err = LoadCreds(filepath.Join(t.TempDir(), "absent"), []string{"ASC_KEY_ID=envonly"})
	if err != nil || loaded.KeyID != "envonly" {
		t.Fatal(loaded, err)
	}
}

type handlerTransport struct{ handler http.Handler }

func (h handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, r)
	return w.Result(), nil
}

func testHTTP(t *testing.T, handler http.Handler) (base string, client *http.Client, close func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			if !strings.Contains(fmt.Sprint(r), "operation not permitted") {
				panic(r)
			}
			t.Log("sandbox denies listener sockets; exercising handler through an in-memory HTTP transport")
			base, client, close = "https://asc.test", &http.Client{Transport: handlerTransport{handler}}, func() {}
		}
	}()
	s := httptest.NewServer(handler)
	return s.URL, s.Client(), s.Close
}

func TestClient(t *testing.T) {
	creds, _ := testKey(t)
	var polls atomic.Int32
	var invalid, unauthorized, existing atomic.Bool
	var posted, patched, review atomic.Int32
	base, httpClient, closeHTTP := testHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || len(strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")) != 3 {
			t.Error("missing JWT")
		}
		w.Header().Set("Content-Type", "application/json")
		if unauthorized.Load() {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"errors":[{"status":"401","code":"NOT_AUTHORIZED","title":"Unauthorized","detail":"Check key"}]}`)
			return
		}
		switch r.URL.Path {
		case "/apps":
			if r.Method != "GET" || r.URL.Query().Get("limit") != "10" {
				t.Error(r.URL)
			}
			fmt.Fprint(w, `{"data":[{"id":"app","attributes":{"name":"Example","bundleId":"com.example.app"}}]}`)
		case "/bundleIds":
			if r.Method == "POST" {
				var body struct {
					Data struct {
						Type       string
						Attributes map[string]string
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body.Data.Type != "bundleIds" || body.Data.Attributes["identifier"] != "com.example.app" || body.Data.Attributes["platform"] != "IOS" {
					t.Error(body)
				}
				posted.Add(1)
			} else if r.URL.Query().Get("limit") != "100" {
				t.Error(r.URL)
			}
			if r.Method == "GET" {
				fmt.Fprint(w, `{"data":[{"id":"bundle","attributes":{"identifier":"com.example.app","name":"Example","platform":"IOS"}}]}`)
			} else {
				fmt.Fprint(w, `{"data":{"id":"bundle","attributes":{"identifier":"com.example.app","name":"Example","platform":"IOS"}}}`)
			}
		case "/builds":
			if r.URL.Query().Get("filter[app]") != "app" || r.URL.Query().Get("filter[version]") != "42" {
				t.Error(r.URL)
			}
			state := "PROCESSING"
			if polls.Add(1) > 1 {
				state = "VALID"
			}
			if invalid.Load() {
				state = "INVALID"
			}
			fmt.Fprintf(w, `{"data":[{"id":"build","attributes":{"version":"42","processingState":%q}}]}`, state)
		case "/betaBuildLocalizations":
			if r.Method == "GET" {
				if r.URL.Query().Get("filter[build]") != "build" || r.URL.Query().Get("filter[locale]") != "en-US" {
					t.Error(r.URL)
				}
				if existing.Load() {
					fmt.Fprint(w, `{"data":[{"id":"loc","attributes":{"locale":"en-US"}}]}`)
				} else {
					fmt.Fprint(w, `{"data":[]}`)
				}
			} else {
				var b map[string]any
				if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
					t.Error(err)
				}
				if !strings.Contains(fmt.Sprint(b), "release notes") {
					t.Error(b)
				}
				posted.Add(1)
				fmt.Fprint(w, `{"data":{"id":"loc"}}`)
			}
		case "/betaBuildLocalizations/loc":
			if r.Method != "PATCH" {
				t.Error(r.Method)
			}
			patched.Add(1)
			w.WriteHeader(204)
		case "/betaAppReviewSubmissions":
			if r.Method != "POST" {
				t.Error(r.Method)
			}
			b, _ := io.ReadAll(r.Body)
			if !bytes.Contains(b, []byte(`"id":"build"`)) || !bytes.Contains(b, []byte(`"type":"betaAppReviewSubmissions"`)) {
				t.Error(string(b))
			}
			review.Add(1)
			w.WriteHeader(201)
			fmt.Fprint(w, `{"data":{"id":"submission"}}`)
		default:
			t.Error("unexpected request", r.URL)
			w.WriteHeader(404)
		}
	}))
	defer closeHTTP()
	client := &Client{BaseURL: base, HTTP: httpClient, Creds: creds}
	ctx := context.Background()
	apps, err := client.VerifyAuth(ctx)
	if err != nil || len(apps) != 1 || apps[0].BundleID != "com.example.app" {
		t.Fatal(apps, err)
	}
	ids, err := client.ListBundleIDs(ctx)
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
	id, err := client.RegisterBundleID(ctx, "com.example.app", "Example")
	if err != nil || id.ID != "bundle" {
		t.Fatal(id, err)
	}
	build, err := client.WaitForBuildValid(ctx, "app", "42", time.Millisecond)
	if err != nil || build.ProcessingState != "VALID" || polls.Load() != 2 {
		t.Fatal(build, err, polls.Load())
	}
	invalid.Store(true)
	if _, err = client.WaitForBuildValid(ctx, "app", "42", time.Millisecond); err == nil || !strings.Contains(err.Error(), "INVALID") {
		t.Fatal(err)
	}
	invalid.Store(false)
	polls.Store(-100)
	timeout, cancel := context.WithTimeout(ctx, 5*time.Millisecond)
	defer cancel()
	if _, err = client.WaitForBuildValid(timeout, "app", "42", time.Hour); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err = client.SetBetaWhatsNew(ctx, "build", "en-US", "release notes"); err != nil {
		t.Fatal(err)
	}
	existing.Store(true)
	if err = client.SetBetaWhatsNew(ctx, "build", "en-US", "release notes"); err != nil {
		t.Fatal(err)
	}
	if err = client.SubmitBetaReview(ctx, "build"); err != nil {
		t.Fatal(err)
	}
	if posted.Load() != 2 || patched.Load() != 1 || review.Load() != 1 {
		t.Fatal(posted.Load(), patched.Load(), review.Load())
	}
	unauthorized.Store(true)
	_, err = client.VerifyAuth(ctx)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 401 || !strings.Contains(err.Error(), "Unauthorized") {
		t.Fatal(err)
	}
}

func thinMachO(cpu, platform, cmd uint32) []byte {
	b := make([]byte, 56)
	for i, v := range []uint32{0xfeedfacf, cpu, 0, 2, 1, 24, 0, 0, cmd, 24, platform, 0, 0, 0} {
		binary.LittleEndian.PutUint32(b[i*4:], v)
	}
	return b
}
func fatMachO(thin []byte) []byte {
	b := make([]byte, 32+len(thin))
	for i, v := range []uint32{0xcafebabe, 1, 0x0100000c, 0, 32, uint32(len(thin)), 3, 0} {
		binary.BigEndian.PutUint32(b[i*4:], v)
	}
	copy(b[32:], thin)
	return b
}
func makeIPA(t *testing.T, exe []byte, profile bool, plist []byte, icon []byte, extras ...map[string][]byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "Example.ipa")
	f, e := os.Create(p)
	if e != nil {
		t.Fatal(e)
	}
	w := zip.NewWriter(f)
	if plist == nil {
		plist = []byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleExecutable</key><string>Example</string></dict></plist>`)
	}
	entries := map[string][]byte{"Info.plist": plist, "Example": exe}
	if profile {
		entries["embedded.mobileprovision"] = []byte("profile")
	}
	if icon == nil {
		entries["Assets.car"] = []byte("assets")
	} else {
		entries["AppIcon60x60.png"] = icon
	}
	for _, extra := range extras {
		for k, v := range extra {
			entries[k] = v
		}
	}
	for name, b := range entries {
		e, err := w.Create("Payload/Example.app/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = e.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	return p
}
func TestIPA(t *testing.T) {
	for _, tt := range []struct {
		name    string
		exe     []byte
		profile bool
		plist   []byte
		want    error
		binary  bool
	}{
		{"device", thinMachO(0x0100000c, 1, 0x32), true, nil, nil, false},
		{"fat device", fatMachO(thinMachO(0x0100000c, 1, 0x32)), true, nil, nil, false},
		{"legacy device", thinMachO(0x0100000c, 0, 0x24), true, nil, nil, false},
		{"simulator", thinMachO(0x0100000c, 7, 0x32), true, nil, ErrIncompatiblePlatform, false},
		{"intel", thinMachO(0x01000007, 1, 0x32), true, nil, ErrIncompatiblePlatform, false},
		{"macos", thinMachO(0x0100000c, 1, 0x25), true, nil, ErrIncompatiblePlatform, false},
		{"no profile", thinMachO(0x0100000c, 1, 0x32), false, nil, errors.New("profile"), false},
		{"binary plist", thinMachO(0x0100000c, 1, 0x32), true, []byte("bplist00fixture"), nil, true},
		{"bad plist", thinMachO(0x0100000c, 1, 0x32), true, []byte("not a plist"), errors.New("plist"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := makeIPA(t, tt.exe, tt.profile, tt.plist, nil)
			r, e := ValidateIPA(p)
			if tt.want != nil {
				if e == nil {
					t.Fatal("accepted invalid archive")
				}
				if tt.want == ErrIncompatiblePlatform && !errors.Is(e, tt.want) {
					t.Fatal(e)
				}
			} else if e != nil || !r.Arm64 || !r.Provisioned || !r.HasIcons || r.BinaryPlist != tt.binary {
				t.Fatalf("%+v %v", r, e)
			}
		})
	}
	var pngbuf bytes.Buffer
	im := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	im.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 128})
	if err := png.Encode(&pngbuf, im); err != nil {
		t.Fatal(err)
	}
	p := makeIPA(t, thinMachO(0x0100000c, 1, 0x32), true, nil, pngbuf.Bytes())
	if _, e := ValidateIPA(p); e == nil || !strings.Contains(e.Error(), "alpha") {
		t.Fatal(e)
	}
	// A smaller device executable must not disguise a simulator's main executable.
	sim := append(thinMachO(0x0100000c, 7, 0x32), make([]byte, 1024)...)
	p = makeIPA(t, sim, true, []byte("bplist00fixture"), nil, map[string][]byte{"Helper": thinMachO(0x0100000c, 1, 0x32)})
	if _, e := ValidateIPA(p); !errors.Is(e, ErrIncompatiblePlatform) {
		t.Fatal(e)
	}
}
func TestExportOptions(t *testing.T) {
	b, e := BuildExportOptionsPlist(ExportSpec{TeamID: "A&B<team>", UploadSymbols: true})
	if e != nil {
		t.Fatal(e)
	}
	d := xml.NewDecoder(bytes.NewReader(b))
	for {
		_, e = d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	for _, want := range []string{"app-store-connect", "automatic", "A&amp;B&lt;team&gt;", "<true/>", "<false/>", "manageAppVersionAndBuildNumber"} {
		if !bytes.Contains(b, []byte(want)) {
			t.Fatal(string(b))
		}
	}
	if _, e = BuildExportOptionsPlist(ExportSpec{Method: "invalid"}); e == nil {
		t.Fatal("invalid method accepted")
	}
	if _, e = BuildExportOptionsPlist(ExportSpec{SigningStyle: "invalid"}); e == nil {
		t.Fatal("invalid signing style accepted")
	}
}

type mockRemote struct {
	t        *testing.T
	args     [][]string
	staged   map[string][]byte
	local    []string
	fail     string
	fetch    []byte
	canceled bool
}

func (m *mockRemote) run(ctx context.Context, args, env []string) (string, error) {
	m.t.Helper()
	m.args = append(m.args, append([]string(nil), args...))
	joined := strings.Join(args, " ")
	for _, secret := range []string{"RAW-keychain-password!", "RAW-p12-password!", "-----BEGIN PRIVATE KEY-----"} {
		if strings.Contains(joined, secret) {
			m.t.Fatal("secret in argv", args)
		}
	}
	if args[0] == "scp" {
		from, to := args[len(args)-2], args[len(args)-1]
		if strings.Contains(from, ":.blackburn/") || strings.Contains(from, ":'.blackburn/") {
			return "", os.WriteFile(to, m.fetch, 0600)
		}
		b, err := os.ReadFile(from)
		if err != nil {
			return "", err
		}
		st, err := os.Stat(from)
		if err != nil {
			return "", err
		}
		if strings.HasSuffix(from, ".p8") || strings.HasSuffix(from, ".p12") || strings.HasSuffix(from, ".env") {
			if st.Mode().Perm() != 0600 {
				m.t.Fatal("secret mode", st.Mode())
			}
		}
		if m.staged == nil {
			m.staged = map[string][]byte{}
		}
		m.staged[filepath.Base(from)] = b
		if strings.HasPrefix(filepath.Base(filepath.Dir(from)), "blackburn-asc-") {
			m.local = append(m.local, from)
		}
		if filepath.Base(from) == "job.sh" || filepath.Base(from) == "secrets.env" {
			cmd := exec.Command("bash", "-n")
			cmd.Stdin = bytes.NewReader(b)
			if out, e := cmd.CombinedOutput(); e != nil {
				m.t.Fatalf("bad shell: %s %v\n%s", out, e, b)
			}
		}
	}
	if m.fail != "" && strings.Contains(joined, m.fail) {
		if m.canceled && ctx.Err() != nil {
			m.t.Error("cleanup used canceled context")
		}
		return "", errors.New("mock failure")
	}
	if strings.Contains(joined, "/bin/bash ") {
		return "  1) ABCD \"Apple Distribution: Example\"\n  1 valid identities found\nBLACKBURN_PROFILES\n/Users/build/Library/MobileDevice/Provisioning Profiles/example.mobileprovision\n", nil
	}
	return "", nil
}
func (m *mockRemote) assertCleaned(t *testing.T) {
	t.Helper()
	if len(m.args) == 0 {
		t.Fatal("no commands")
	}
	last := strings.Join(m.args[len(m.args)-1], " ")
	if !strings.Contains(last, "rm -f") || !strings.Contains(last, ".p8") || !strings.Contains(last, "rm -rf") {
		t.Fatal("missing cleanup", last)
	}
	for _, p := range m.local {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatal("local staging remains", p, err)
		}
	}
}
func TestKeychain(t *testing.T) {
	ep := config.Endpoint{Provider: "blackburn", SSH: "blackburn", Architecture: "x86_64"}
	ctx := context.Background()
	creds, _ := testKey(t)
	t.Run("dry run", func(t *testing.T) {
		m := &mockRemote{t: t}
		k := KeychainManager{Run: m.run}
		p, e := k.InitKeychain(ctx, ep, "", "RAW-keychain-password!", true)
		if e != nil || len(p) == 0 {
			t.Fatal(p, e)
		}
		r, e := k.ImportP12(ctx, ep, "missing.p12", "", "RAW-keychain-password!", "RAW-p12-password!", true)
		if e != nil || len(r.Plan) == 0 {
			t.Fatal(r, e)
		}
		for _, method := range []string{"auto", "match", "sigh"} {
			if _, e = k.SyncProvisioning(ctx, ep, SyncProvisioningOpts{Method: method, DryRun: true}); e != nil {
				t.Fatal(e)
			}
		}
		if len(m.args) != 0 {
			t.Fatal("dry run executed commands")
		}
	})
	t.Run("init", func(t *testing.T) {
		m := &mockRemote{t: t}
		_, e := (KeychainManager{Run: m.run}).InitKeychain(ctx, ep, "", "RAW-keychain-password!", false)
		if e != nil {
			t.Fatal(e)
		}
		m.assertCleaned(t)
		s := string(m.staged["job.sh"])
		for _, want := range []string{"sec create-keychain", "sec unlock-keychain", "-lut 21600", "security list-keychains -d user", "trap restore EXIT", "security -i"} {
			if !strings.Contains(s, want) {
				t.Fatal("missing", want, s)
			}
		}
		if strings.Contains(s, "RAW-keychain-password!") {
			t.Fatal("password in job script")
		}
		if !bytes.Contains(m.staged["secrets.env"], []byte("RAW-keychain-password!")) {
			t.Fatal("password not staged")
		}
	})
	t.Run("import", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "cert.p12")
		if err := os.WriteFile(p, []byte("p12 fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		m := &mockRemote{t: t}
		r, e := (KeychainManager{Run: m.run}).ImportP12(ctx, ep, p, "", "RAW-keychain-password!", "RAW-p12-password!", false)
		if e != nil || len(r.Identities) != 1 || len(r.Profiles) != 1 {
			t.Fatal(r, e)
		}
		m.assertCleaned(t)
		s := string(m.staged["job.sh"])
		for _, want := range []string{"sec import", "-f pkcs12 -T /usr/bin/codesign -T /usr/bin/security", "sec set-key-partition-list -S apple-tool:,apple:,codesign: -s", "trap 'rm -f", "*.p12"} {
			if !strings.Contains(s, want) {
				t.Fatal("missing", want)
			}
		}
	})
	for _, method := range []string{"auto", "match", "sigh"} {
		t.Run(method, func(t *testing.T) {
			m := &mockRemote{t: t}
			_, e := (KeychainManager{Run: m.run}).SyncProvisioning(ctx, ep, SyncProvisioningOpts{Method: method, Credentials: creds, BundleID: "com.example.app", ReadOnly: true})
			if e != nil {
				t.Fatal(e)
			}
			m.assertCleaned(t)
			if method != "auto" && !bytes.Contains(m.staged["Fastfile"], []byte("app_store_connect_api_key")) {
				t.Fatal("missing fastlane authentication")
			}
		})
	}
	for _, tt := range []struct{ name, pass string }{{"../login", "secret"}, {"name", "bad\npassword"}} {
		if _, e := (KeychainManager{}).InitKeychain(ctx, ep, tt.name, tt.pass, true); e == nil {
			t.Fatal("invalid keychain input accepted")
		}
	}
}
func TestDeployment(t *testing.T) {
	creds, _ := testKey(t)
	ep := config.Endpoint{Provider: "remote-mac", SSH: "build-mac", Architecture: "arm64"}
	ctx := context.Background()
	ipa := makeIPA(t, thinMachO(0x0100000c, 1, 0x32), true, nil, nil)
	ipaBytes, e := os.ReadFile(ipa)
	if e != nil {
		t.Fatal(e)
	}
	for _, framework := range []string{"native", "react-native", "flutter"} {
		for _, dry := range []bool{true, false} {
			t.Run(fmt.Sprintf("archive/%s/dry=%t", framework, dry), func(t *testing.T) {
				m := &mockRemote{t: t, fetch: ipaBytes}
				req := ArchiveRequest{Framework: framework, ProjectDir: "/Users/build/Example", Workspace: "Example.xcworkspace", Scheme: "Example", OutputDir: t.TempDir(), DryRun: dry}
				r, e := (Deployer{Run: m.run}).ArchiveAndExport(ctx, ep, creds, req)
				if e != nil {
					t.Fatal(e)
				}
				if !strings.Contains(strings.Join(r.Plan, " "), "AuthKey_KEY123.p8") {
					t.Fatal(r)
				}
				if dry {
					if len(m.args) != 0 {
						t.Fatal("dry archive executed")
					}
					return
				}
				m.assertCleaned(t)
				s := string(m.staged["job.sh"])
				for _, want := range []string{"xcodebuild archive", "generic/platform=iOS", "xcodebuild -exportArchive", "-authenticationKeyPath", "-authenticationKeyID", "-authenticationKeyIssuerID", "*.p8"} {
					if !strings.Contains(s, want) {
						t.Fatal("missing", want, s)
					}
				}
				if _, e = ValidateIPA(r.IPAPath); e != nil {
					t.Fatal(e)
				}
			})
		}
	}
	for _, dry := range []bool{true, false} {
		t.Run(fmt.Sprintf("validate upload/dry=%t", dry), func(t *testing.T) {
			m := &mockRemote{t: t}
			d := Deployer{Run: m.run}
			v, e := d.ValidateRemote(ctx, ep, creds, ipa, false, dry)
			if e != nil || !v.IPA.Arm64 {
				t.Fatal(v, e)
			}
			if !dry {
				m.assertCleaned(t)
				if !bytes.Contains(m.staged["job.sh"], []byte("--validate-app")) {
					t.Fatal("not validating")
				}
			}
			u, e := d.Upload(ctx, ep, creds, nil, UploadRequest{IPAPath: ipa, Track: "appstore", DryRun: dry})
			if e != nil || !u.IPA.Arm64 {
				t.Fatal(u, e)
			}
			if dry {
				if len(m.args) != 0 {
					t.Fatal("dry run executed")
				}
			} else {
				m.assertCleaned(t)
				if !bytes.Contains(m.staged["job.sh"], []byte("--upload-app")) {
					t.Fatal("not uploading")
				}
			}
		})
	}
	m := &mockRemote{t: t}
	if _, e = (Deployer{Run: m.run}).ValidateRemote(ctx, config.Endpoint{}, Credentials{}, ipa, true, false); e != nil || len(m.args) != 0 {
		t.Fatal("offline validation contacted remote", e)
	}
	bad := makeIPA(t, thinMachO(0x0100000c, 7, 0x32), true, nil, nil)
	if _, e = (Deployer{Run: m.run}).ValidateRemote(ctx, ep, creds, bad, false, true); !errors.Is(e, ErrIncompatiblePlatform) {
		t.Fatal(e)
	}
	if _, e = (Deployer{Run: m.run}).Upload(ctx, ep, creds, nil, UploadRequest{IPAPath: bad, DryRun: true}); !errors.Is(e, ErrIncompatiblePlatform) {
		t.Fatal(e)
	}
	if len(m.args) != 0 {
		t.Fatal("invalid IPA reached remote")
	}
	for _, failure := range []string{"/AuthKey_KEY123.p8", "/bin/bash "} {
		t.Run("cleanup failure "+failure, func(t *testing.T) {
			m := &mockRemote{t: t, fail: failure}
			_, e := (Deployer{Run: m.run}).ValidateRemote(ctx, ep, creds, ipa, false, false)
			if e == nil {
				t.Fatal("mock failure swallowed")
			}
			m.assertCleaned(t)
		})
	}
}
func TestSecurityStdin(t *testing.T) {
	dir := t.TempDir()
	capture := filepath.Join(dir, "stdin")
	stub := filepath.Join(dir, "security")
	if e := os.WriteFile(stub, []byte("#!/bin/bash\n[ \"$#\" -eq 1 ] && [ \"$1\" = '-i' ] || exit 90\ncat > "+quote(capture)+"\nexit 17\n"), 0700); e != nil {
		t.Fatal(e)
	}
	body := strings.ReplaceAll(securityStdin, "/usr/bin/security", quote(stub)) + "\nsec unlock-keychain -p " + quote("pass'\"\\$ word") + " " + quote("/Users/build/keychain") + "\n"
	p := filepath.Join(dir, "job.sh")
	if e := os.WriteFile(p, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
	e := exec.Command("bash", p).Run()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 17 {
		t.Fatal("security command failure lost", e)
	}
	b, e := os.ReadFile(capture)
	if e != nil {
		t.Fatal(e)
	}
	want := "\"unlock-keychain\" \"-p\" \"pass'\\\"\\\\$ word\" \"/Users/build/keychain\" \n"
	if string(b) != want {
		t.Fatalf("stdin quoting: got %q want %q", b, want)
	}
}

func TestUploadTestFlight(t *testing.T) {
	creds, _ := testKey(t)
	ep := config.Endpoint{Provider: "blackburn", SSH: "blackburn"}
	ipa := makeIPA(t, thinMachO(0x0100000c, 1, 0x32), true, nil, nil)
	for _, wait := range []bool{true, false} {
		t.Run(fmt.Sprintf("wait=%t", wait), func(t *testing.T) {
			var polled, notes, reviews atomic.Int32
			base, httpClient, closeHTTP := testHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/builds":
					polled.Add(1)
					fmt.Fprint(w, `{"data":[{"id":"build","attributes":{"version":"42","processingState":"VALID"}}]}`)
				case "/betaBuildLocalizations":
					if r.Method == "GET" {
						fmt.Fprint(w, `{"data":[]}`)
					} else {
						notes.Add(1)
						w.WriteHeader(201)
						fmt.Fprint(w, `{"data":{"id":"loc"}}`)
					}
				case "/betaAppReviewSubmissions":
					reviews.Add(1)
					w.WriteHeader(201)
					fmt.Fprint(w, `{"data":{"id":"submission"}}`)
				default:
					t.Error(r.URL)
					w.WriteHeader(404)
				}
			}))
			defer closeHTTP()
			client := &Client{BaseURL: base, HTTP: httpClient, Creds: creds}
			m := &mockRemote{t: t}
			r, e := (Deployer{Run: m.run}).Upload(context.Background(), ep, creds, client, UploadRequest{IPAPath: ipa, AppID: "app", BuildNumber: "42", Track: "testflight", ReleaseNotes: "new features", Wait: wait, PollInterval: time.Millisecond})
			if e != nil || r.Build.ID != "build" || polled.Load() != 1 || notes.Load() != 1 || reviews.Load() != 1 {
				t.Fatal(r, e, polled.Load(), notes.Load(), reviews.Load())
			}
			m.assertCleaned(t)
		})
	}
}
func TestCanceledGuestCleanup(t *testing.T) {
	c, _ := testKey(t)
	ep := config.Endpoint{Provider: "blackburn", SSH: "blackburn"}
	ipa := makeIPA(t, thinMachO(0x0100000c, 1, 0x32), true, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &mockRemote{t: t}
	run := func(ctx context.Context, args, env []string) (string, error) {
		out, err := m.run(ctx, args, env)
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "/bin/bash ") {
			cancel()
			return "", context.Canceled
		}
		if strings.Contains(joined, "rm -rf") && ctx.Err() != nil {
			t.Fatal("cleanup inherited canceled context")
		}
		return out, err
	}
	_, err := (Deployer{Run: run}).ValidateRemote(ctx, ep, c, ipa, false, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	m.assertCleaned(t)
}
func TestSigningStatus(t *testing.T) {
	var called bool
	run := func(ctx context.Context, args, env []string) (string, error) {
		called = true
		s := strings.Join(args, " ")
		for _, want := range []string{"security find-identity -v -p codesigning", "Library/Developer/Xcode/UserData/Provisioning Profiles", "Library/MobileDevice/Provisioning Profiles"} {
			if !strings.Contains(s, want) {
				t.Fatal("missing", want)
			}
		}
		return "1) ABC \"Apple Distribution\"\nBLACKBURN_PROFILES\n/profile.mobileprovision\n", nil
	}
	r, e := (KeychainManager{Run: run}).SigningStatus(context.Background(), config.Endpoint{Provider: "blackburn", SSH: "blackburn"}, "")
	if e != nil || !called || len(r.Identities) != 1 || len(r.Profiles) != 1 {
		t.Fatal(r, e)
	}
}
