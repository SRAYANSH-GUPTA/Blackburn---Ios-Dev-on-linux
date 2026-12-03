package diagnostics

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackburn/internal/config"
)

const ipsFixture = `{
 "app_name":"Example", "timestamp":"2026-11-27 10:00:00 +0000", "os_version":"macOS 26.1", "incident_id":"incident-123"
}
{
 "bundleInfo":{"CFBundleIdentifier":"org.example.app"},
 "exception":{"type":"EXC_BAD_ACCESS","signal":"SIGSEGV","subtype":"KERN_INVALID_ADDRESS","codes":"0x1, 0x0"},
 "termination":{"namespace":"SIGNAL","code":11,"indicator":"Segmentation fault: 11"},
 "faultingThread":1,
 "usedImages":[{"base":4294967296,"size":4096,"uuid":"ABCDEF00-1111-2222-3333-444444444444","path":"/Applications/Example.app/Example","name":"Example","arch":"arm64"}],
 "threads":[{"frames":[]},{"frames":[{"imageIndex":0,"imageOffset":32},{"imageIndex":0,"imageOffset":64,"symbol":"main","symbolLocation":4}]}]
}`

var testEndpoint = config.Endpoint{Provider: "remote-mac", SSH: "test-mac", Architecture: "arm64"}

func localIPS(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "crash.ips")
	if err := os.WriteFile(p, []byte(ipsFixture), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}
func TestParseIPS(t *testing.T) {
	r, err := ParseIPS([]byte(ipsFixture))
	if err != nil {
		t.Fatal(err)
	}
	if r.Header.AppName != "Example" || r.Header.BundleID != "org.example.app" || r.Header.IncidentID != "incident-123" || r.Header.OSVersion != "macOS 26.1" || r.Header.Timestamp == "" {
		t.Fatalf("header: %+v", r.Header)
	}
	if r.Exception.Type != "EXC_BAD_ACCESS" || r.Exception.Signal != "SIGSEGV" || r.Termination != "SIGNAL 11 Segmentation fault: 11" || r.FaultingThread != 1 || len(r.Frames) != 2 || r.Frames[0].Address != "0x100000020" || r.UsedImages[0].Index != 0 {
		t.Fatalf("report: %+v", r)
	}
	for _, raw := range []string{"", "{", "null", "[]", "{}", ipsFixture + "garbage", strings.Replace(ipsFixture, `"faultingThread":1`, `"faultingThread":9`, 1)} {
		if _, err := ParseIPS([]byte(raw)); err == nil {
			t.Errorf("accepted malformed report %q", raw)
		}
	}
	// Compact NDJSON and a standalone payload both use the same decoder path.
	for _, raw := range []string{strings.ReplaceAll(ipsFixture, "\n", ""), ipsFixture[strings.Index(ipsFixture, "\n{")+1:]} {
		if _, err := ParseIPS([]byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
}
func TestSymbolicate(t *testing.T) {
	p := localIPS(t)
	var calls []string
	c := Client{Env: []string{"TEST=1"}, Run: func(_ context.Context, args, env []string) (string, error) {
		if len(env) != 1 {
			t.Fatal("environment lost")
		}
		cmd := args[len(args)-1]
		calls = append(calls, cmd)
		if strings.Contains(cmd, "dwarfdump") {
			return "UUID: ABCDEF00-1111-2222-3333-444444444444 (arm64) /tmp/Example.dSYM/Contents/Resources/DWARF/Example", nil
		}
		if !strings.Contains(cmd, "-l 0x100000000 0x100000020 0x100000040") || !strings.Contains(cmd, "Contents/Resources/DWARF") {
			t.Fatalf("atos: %s", cmd)
		}
		return "crash() (in Example) (/src/App.swift:42)\nmain (in Example) (App.swift:50)", nil
	}}
	r, err := c.Symbolicate(context.Background(), testEndpoint, p, "/tmp/Example.dSYM", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || r.DSYMUUID == "" || r.Report.Frames[0].SourceFile != "/src/App.swift" || r.Report.Frames[0].SourceLine != 42 || !strings.Contains(r.Report.Frames[0].Resolved, "crash()") {
		t.Fatalf("result: %+v", r)
	}
	c.Run = func(context.Context, []string, []string) (string, error) { t.Fatal("dry run executed"); return "", nil }
	r, err = c.Symbolicate(context.Background(), testEndpoint, p, "/tmp/App's.dSYM", true)
	if err != nil || len(r.Commands) != 2 || !strings.Contains(r.Commands[1][len(r.Commands[1])-1], "0x100000020") {
		t.Fatalf("dry run: %+v %v", r, err)
	}
	r, err = c.Symbolicate(context.Background(), testEndpoint, "remote:~/Library/Logs/DiagnosticReports/a.ips", "", true)
	if err != nil || len(r.Commands) != 1 {
		t.Fatalf("remote dry run: %+v %v", r, err)
	}
	c.Run = func(context.Context, []string, []string) (string, error) {
		return "UUID: 00000000-1111-2222-3333-444444444444 (arm64) foo", nil
	}
	if _, err = c.Symbolicate(context.Background(), testEndpoint, p, "wrong.dSYM", false); err == nil {
		t.Fatal("UUID mismatch accepted")
	}
}
func TestListCrashes(t *testing.T) {
	c := Client{Run: func(_ context.Context, args, env []string) (string, error) {
		cmd := args[len(args)-1]
		if !strings.Contains(cmd, "DiagnosticReports/*.ips") || !strings.Contains(cmd, "Example") {
			t.Fatalf("list command: %s", cmd)
		}
		return `[{"name":"old.ips","path":"/old.ips","mod_time":"2026-11-26","size":10},{"name":"new.ips","path":"/new.ips","mod_time":"2026-11-27","size":20}]`, nil
	}}
	files, err := c.ListCrashes(context.Background(), testEndpoint, "Example")
	if err != nil || len(files) != 2 || files[0].Name != "new.ips" || files[0].Size != 20 {
		t.Fatalf("files: %+v %v", files, err)
	}
}
func TestRecordProfile(t *testing.T) {
	calls := 0
	c := Client{Run: func(_ context.Context, args, env []string) (string, error) {
		calls++
		if strings.Contains(args[len(args)-1], "--toc") {
			return `<trace-toc><run><data><table schema="time-profile" attributes="cpu"/><table schema="samples"/></data></run><run><data><table schema="other"/></data></run></trace-toc>`, nil
		}
		return "", nil
	}}
	opts := ProfileOptions{UDID: "sim-123", BundleID: "org.example.app", Template: "time-profiler"}
	r, err := c.RecordProfile(context.Background(), testEndpoint, opts)
	if err != nil || calls != 2 || r.DurationSec != 10 || len(r.Tables) != 3 || r.Tables[0].Schema != "time-profile" || r.Tables[0].Attributes != "cpu" || r.RawTOC == "" {
		t.Fatalf("profile: %+v %v", r, err)
	}
	for key, name := range profileTemplates {
		opts.Template = key
		opts.DryRun = true
		opts.OutputPath = "capture.trace"
		r, err = c.RecordProfile(context.Background(), testEndpoint, opts)
		recordArg := r.Commands[0][len(r.Commands[0])-1]
		if err != nil || len(r.Commands) != 3 || !strings.Contains(recordArg, name) || !strings.Contains(recordArg, "launchctl list") || !strings.Contains(recordArg, "CFBundleExecutable") || !strings.Contains(recordArg, `--attach "$target"`) || r.Commands[2][0] != "scp" || calls != 2 {
			t.Fatalf("dry run: %+v %v", r, err)
		}
	}
	for _, duration := range []int{-1, 301} {
		opts.DurationSec = duration
		if _, err = c.RecordProfile(context.Background(), testEndpoint, opts); err == nil {
			t.Fatal("duration accepted")
		}
	}
	opts.DurationSec = 1
	opts.Template = "invalid"
	if _, err = c.RecordProfile(context.Background(), testEndpoint, opts); err == nil {
		t.Fatal("template accepted")
	}
	opts.Template = "leaks"
	opts.UDID = ""
	if _, err = c.RecordProfile(context.Background(), testEndpoint, opts); err == nil {
		t.Fatal("empty UDID accepted")
	}
	opts.UDID = "sim"
	opts.BundleID = ""
	if _, err = c.RecordProfile(context.Background(), testEndpoint, opts); err == nil {
		t.Fatal("empty bundle accepted")
	}
	opts.BundleID = "org.example"
	opts.DryRun = false
	c.Run = func(context.Context, []string, []string) (string, error) { return "", errors.New("guest unavailable") }
	if _, err = c.RecordProfile(context.Background(), testEndpoint, opts); err == nil {
		t.Fatal("runner error swallowed")
	}
}

func TestGuestCrashAndErrorBoundaries(t *testing.T) {
	calls := 0
	c := Client{Run: func(_ context.Context, args, env []string) (string, error) {
		calls++
		script := args[len(args)-1]
		if strings.HasPrefix(script, "cat ") {
			return ipsFixture, nil
		}
		return "crash() (in Example) (App.swift:7)\nmain (in Example) (App.swift:8)", nil
	}}
	r, err := c.Symbolicate(context.Background(), testEndpoint, "~/Library/Logs/DiagnosticReports/Example.ips", "", false)
	if err != nil || calls != 2 || r.Report.Frames[0].SourceLine != 7 {
		t.Fatalf("guest crash: %+v %v", r, err)
	}
	c.Run = func(context.Context, []string, []string) (string, error) { return "invalid", nil }
	if _, err := c.ListCrashes(context.Background(), testEndpoint, ""); err == nil {
		t.Fatal("invalid crash list accepted")
	}
	if _, err := c.Symbolicate(context.Background(), testEndpoint, localIPS(t), "", false); err == nil {
		t.Fatal("wrong atos line count accepted")
	}
	if _, err := c.RecordProfile(context.Background(), testEndpoint, ProfileOptions{UDID: "sim", BundleID: "org.example", Template: "leaks"}); err == nil {
		t.Fatal("invalid XML accepted")
	}
	c.Run = func(context.Context, []string, []string) (string, error) {
		t.Fatal("invalid endpoint executed")
		return "", nil
	}
	for _, ep := range []config.Endpoint{{Provider: "direct-ios"}, {Provider: "remote-mac", SSH: "-bad"}, {Provider: "blackburn", SSH: "bad host"}} {
		if _, err := c.ListCrashes(context.Background(), ep, ""); err == nil {
			t.Fatal("invalid endpoint accepted")
		}
	}
}
