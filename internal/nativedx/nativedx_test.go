package nativedx

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"blackburn/internal/config"
)

func TestRemoteWorkspacePath(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "ios"), 0700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(filepath.Join(dir, "ios")))
	want := "/Users/test/.blackburn/workspaces/" + hex.EncodeToString(sum[:8])
	for _, input := range []string{dir, filepath.Join(dir, "ios")} {
		got, err := RemoteWorkspacePath(input, "/Users/test")
		if err != nil || got != want {
			t.Fatalf("workspace %q, %v; want %q", got, err, want)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "Config"), 0700); err != nil {
		t.Fatal(err)
	}
	sum = sha256.Sum256([]byte(dir))
	got, err := RemoteWorkspacePath(dir, "/Users/test")
	if err != nil || !strings.HasSuffix(got, hex.EncodeToString(sum[:8])) {
		t.Fatalf("root markers: %q, %v", got, err)
	}
}

func TestGenerateBuildServerJSON(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "old.json")
	if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "buildServer.json")); err != nil {
		t.Fatal(err)
	}
	file, err := GenerateBuildServerJSON(dir, "/Users/test/work", "App")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"name": "blackburn-xcode-bsp", "version": "1", "bspVersion": "2.0",
		"languages":          []any{"swift", "objective-c", "objective-cpp", "c", "cpp"},
		"argv":               []any{"blackburn", "lsp", "--dir", dir},
		"blackburnWorkspace": "/Users/test/work", "scheme": "App",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("schema: %#v", got)
	}
	old, _ := os.ReadFile(target)
	if string(old) != "old" {
		t.Fatal("atomic write followed existing symlink")
	}
	st, _ := os.Lstat(file)
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
		t.Fatalf("output mode: %v", st.Mode())
	}
	matches, _ := filepath.Glob(filepath.Join(dir, ".blackburn-*"))
	if len(matches) != 0 {
		t.Fatalf("temporary files remain: %v", matches)
	}
}

func TestRewriteLSPURIs(t *testing.T) {
	payload := []byte(`{"id":9007199254740993,"params":{"uri":"file:///local/My%20App/a%20b.swift","plain":"file:///local/My App/c d.swift","escaped":"file://%2Flocal%2FMy%20App%2Fe.swift","other":"file:///local/My%20Application/a.swift","host":"file://server/local/My%20App/a.swift","text":"ordinary"},"changes":{"file:///local/My%20App/a%20b.swift":[{"uri":"file:///local/My%20App"}]}}`)
	got, err := RewriteLSPURIs(payload, "/local/My App", "/Users/Guest App", true)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(got, &v); err != nil {
		t.Fatal(err)
	}
	params := v["params"].(map[string]any)
	for key, want := range map[string]string{
		"uri": "file:///Users/Guest%20App/a%20b.swift", "plain": "file:///Users/Guest%20App/c%20d.swift",
		"escaped": "file:///Users/Guest%20App/e.swift", "other": "file:///local/My%20Application/a.swift",
		"host": "file://server/local/My%20App/a.swift", "text": "ordinary",
	} {
		if params[key] != want {
			t.Errorf("%s: %v, want %s", key, params[key], want)
		}
	}
	if _, ok := v["changes"].(map[string]any)["file:///Users/Guest%20App/a%20b.swift"]; !ok {
		t.Fatalf("changes key: %s", got)
	}
	if !bytes.Contains(got, []byte("9007199254740993")) {
		t.Fatal("JSON integer lost precision")
	}
	back, err := RewriteLSPURIs(got, "/local/My App", "/Users/Guest App", false)
	if err != nil || !bytes.Contains(back, []byte("file:///local/My%20App/a%20b.swift")) {
		t.Fatalf("reverse: %s, %v", back, err)
	}
	if _, err := RewriteLSPURIs([]byte("{} {}"), "/a", "/b", true); err == nil {
		t.Fatal("accepted trailing JSON")
	}
	if _, err := RewriteLSPURIs([]byte(`{"file:///a/x":1,"file:///b/x":2}`), "/a", "/b", true); err == nil {
		t.Fatal("silently overwrote colliding keys")
	}
}

func TestRewriteDAPPaths(t *testing.T) {
	input := []byte(`{"source":{"path":"/local/a.swift"},"stackFrames":[{"source":{"path":"/local/b.swift"}}],"modules":[{"path":"/local"}],"loadedSources":[{"path":"/local-other/c.swift"}],"breakpoints":{"/local/d.swift":[]}}`)
	got, err := RewriteDAPPaths(input, "/local", "/guest", true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), `"/local/`) || !bytes.Contains(got, []byte("/local-other/c.swift")) {
		t.Fatalf("paths: %s", got)
	}
	back, err := RewriteDAPPaths(got, "/local", "/guest", false)
	var a, b any
	_ = json.Unmarshal(input, &a)
	_ = json.Unmarshal(back, &b)
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("roundtrip: %s, %v", back, err)
	}
}

type shortWriter struct{ bytes.Buffer }

func (w *shortWriter) Write(b []byte) (int, error) {
	if len(b) > 2 {
		b = b[:2]
	}
	return w.Buffer.Write(b)
}

func TestFrames(t *testing.T) {
	var writer shortWriter
	if err := WriteFrame(&writer, []byte("héllo")); err != nil {
		t.Fatal(err)
	}
	b, err := ReadFrame(bufio.NewReaderSize(&writer, 16))
	if err != nil || string(b) != "héllo" {
		t.Fatalf("roundtrip: %q, %v", b, err)
	}
	for _, header := range []string{
		"\r\n", "Content-Length: -1\r\n\r\n", "Content-Length: +1\r\n\r\n",
		"Content-Length: 16777217\r\n\r\n", "Content-Length: 0\r\nContent-Length: 0\r\n\r\n",
		"Content-Length: 1\n\nX", "Content-Length: 1\r\n\r\n", "Content-Length: 1\r\n",
		"X: " + strings.Repeat("a", maxHeaderLine) + "\r\n\r\n",
	} {
		if _, err := ReadFrame(bufio.NewReader(strings.NewReader(header))); err == nil {
			t.Errorf("accepted malformed frame %q", header[:min(len(header), 70)])
		}
	}
	header := "X: " + strings.Repeat("a", 5000) + "\r\ncontent-length: 0\r\n\r\n"
	if _, err := ReadFrame(bufio.NewReaderSize(strings.NewReader(header), 16)); err != nil {
		t.Fatalf("long valid header: %v", err)
	}
	if _, err := ReadFrame(bufio.NewReader(strings.NewReader(""))); err != io.EOF {
		t.Fatalf("empty stream: %v", err)
	}
	if _, err := ReadFrame(bufio.NewReader(strings.NewReader("Content-Length: 1\r\n\r\n"))); err != io.ErrUnexpectedEOF {
		t.Fatalf("truncated body: %v", err)
	}
	if err := WriteFrame(io.Discard, make([]byte, maxBody+1)); err == nil {
		t.Fatal("accepted oversized write")
	}
}

func TestProxies(t *testing.T) {
	for _, protocol := range []string{"lsp", "dap"} {
		t.Run(protocol, func(t *testing.T) {
			localIn, clientWrite := io.Pipe()
			clientRead, localOut := io.Pipe()
			remoteIn, guestWrite := io.Pipe()
			guestRead, remoteOut := io.Pipe()
			defer clientWrite.Close()
			defer clientRead.Close()
			defer guestWrite.Close()
			defer guestRead.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			proxyFn := ProxyLSP
			localPath, guestPath := "file:///local/a.swift", "file:///guest/a.swift"
			if protocol == "dap" {
				proxyFn = ProxyDAP
				localPath, guestPath = "/local/a.swift", "/guest/a.swift"
			}
			go func() { done <- proxyFn(ctx, localIn, localOut, remoteIn, remoteOut, "/local", "/guest") }()
			var wg sync.WaitGroup
			errs := make(chan error, 4)
			write := func(w io.Writer, p string) {
				defer wg.Done()
				for i := 0; i < 20; i++ {
					b, _ := json.Marshal(map[string]any{"path": p, "seq": i})
					if err := WriteFrame(w, b); err != nil {
						errs <- err
						return
					}
				}
			}
			read := func(r io.Reader, p string) {
				defer wg.Done()
				br := bufio.NewReader(r)
				for i := 0; i < 20; i++ {
					b, err := ReadFrame(br)
					if err != nil {
						errs <- err
						return
					}
					var msg struct {
						Path string
						Seq  int
					}
					if err := json.Unmarshal(b, &msg); err != nil {
						errs <- err
						return
					}
					if msg.Path != p || msg.Seq != i {
						errs <- errors.New("wrong rewritten frame: " + string(b))
						return
					}
				}
			}
			wg.Add(4)
			go write(clientWrite, localPath)
			go write(guestWrite, guestPath)
			go read(guestRead, guestPath)
			go read(clientRead, localPath)
			transferred := make(chan struct{})
			go func() { wg.Wait(); close(transferred) }()
			select {
			case <-transferred:
			case <-time.After(5 * time.Second):
				t.Fatal("bidirectional proxy deadlocked")
			}
			close(errs)
			for err := range errs {
				t.Error(err)
			}
			if protocol == "lsp" {
				cancel()
			} else {
				_ = clientWrite.Close()
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("proxy did not stop")
			}
		})
	}
}

func TestGuestCommandsAndLaunch(t *testing.T) {
	ep := config.Endpoint{SSH: "blackburn"}
	wantDAP := []string{"ssh", "-T", "-o", "BatchMode=yes", "blackburn", "xcrun", "lldb-dap"}
	if !reflect.DeepEqual(GuestDAPCommand(ep), wantDAP) {
		t.Fatal("DAP command mismatch")
	}
	badEndpoint := config.Endpoint{SSH: "-oProxyCommand=unexpected"}
	if GuestDAPCommand(badEndpoint) != nil || GuestLSPCommand(badEndpoint, "/tmp") != nil {
		t.Fatal("accepted SSH option as endpoint")
	}
	lsp := GuestLSPCommand(ep, "/Users/test/App's workspace")
	if !reflect.DeepEqual(lsp[:5], wantDAP[:5]) || !strings.Contains(lsp[5], "xcode-select -p") || !strings.Contains(lsp[5], quote("/Users/test/App's workspace")) {
		t.Fatalf("LSP command: %v", lsp)
	}
	for _, output := range []string{"com.example.App: 42195", "notice\ncom.example.App: 42195\r\n", "bad", "com.example.App: 0", "comXexampleXApp: 42195", "com.example.App: 99999999999999999999999999"} {
		run := func(ctx context.Context, args, env []string) (string, error) {
			if !reflect.DeepEqual(env, []string{"TEST=1"}) || !strings.Contains(args[5], "simctl launch --wait-for-debugger 'UDID' 'com.example.App'") {
				t.Errorf("runner arguments: %v, %v", args, env)
			}
			return output, nil
		}
		pid, err := LaunchWaitForDebugger(context.Background(), run, []string{"TEST=1"}, ep, "UDID", "com.example.App")
		valid := strings.HasPrefix(output, "notice") || output == "com.example.App: 42195"
		if valid && (pid != 42195 || err != nil) {
			t.Fatalf("PID: %d, %v", pid, err)
		}
		if !valid && err == nil {
			t.Fatalf("accepted invalid output %q", output)
		}
	}
	sentinel := errors.New("ssh failed")
	_, err := LaunchWaitForDebugger(context.Background(), func(context.Context, []string, []string) (string, error) { return "", sentinel }, nil, ep, "udid", "app")
	if !errors.Is(err, sentinel) {
		t.Fatalf("runner error: %v", err)
	}
}

func TestSnapshotTreeAndDiff(t *testing.T) {
	dir := t.TempDir()
	for _, file := range []string{"Sources/main.swift", "Resources/image.png", "Config/app.xcconfig", "Tests/main.swift", "project.yml", "ignore.txt", "Sources/.git/index", "Sources/.build/a", "Sources/DerivedData/a", "Sources/App.xcodeproj/project.pbxproj"} {
		full := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(file), 0600); err != nil {
			t.Fatal(err)
		}
	}
	prev, err := SnapshotTree(dir)
	if err != nil || len(prev) != 5 {
		t.Fatalf("snapshot: %v, %v", prev, err)
	}
	for file, stamp := range prev {
		if stamp.Size != int64(len(file)) || stamp.ModTimeUnixNano == 0 {
			t.Errorf("stamp %s: %v", file, stamp)
		}
	}
	_ = os.Remove(filepath.Join(dir, "Tests/main.swift"))
	_ = os.WriteFile(filepath.Join(dir, "Sources/main.swift"), []byte("changed"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "Sources/new.swift"), []byte("new"), 0600)
	curr, err := SnapshotTree(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Sources/main.swift", "Sources/new.swift", "Tests/main.swift"}
	if got := DiffSnapshots(prev, curr); !reflect.DeepEqual(got, want) {
		t.Fatalf("diff: %v", got)
	}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("timed out")
		var zero T
		return zero
	}
}

func TestPreviewLoop(t *testing.T) {
	type timer struct {
		delay time.Duration
		tick  chan time.Time
	}
	timers := make(chan timer, 30)
	snapshots := make(chan map[string]FileStamp, 20)
	events := make(chan PreviewEvent, 30)
	builds := make(chan []string, 10)
	results := make(chan error)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	snapshots <- map[string]FileStamp{}
	opts := PreviewOptions{
		Snapshot: func(string) (map[string]FileStamp, error) { return <-snapshots, nil },
		After: func(d time.Duration) <-chan time.Time {
			ch := make(chan time.Time, 1)
			timers <- timer{d, ch}
			return ch
		},
		OnEvent: func(e PreviewEvent) { events <- e },
	}
	done := make(chan error, 1)
	go func() {
		done <- PreviewLoop(ctx, opts, func(ctx context.Context, changed []string) error {
			builds <- append([]string(nil), changed...)
			select {
			case err := <-results:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	event := func(kind string) PreviewEvent {
		t.Helper()
		got := receive(t, events)
		if got.Kind != kind || got.Timestamp.IsZero() {
			t.Fatalf("event: %+v; want %s", got, kind)
		}
		return got
	}
	nextTimer := func(delay time.Duration) timer {
		t.Helper()
		got := receive(t, timers)
		if got.delay != delay {
			t.Fatalf("timer %v, want %v", got.delay, delay)
		}
		return got
	}
	event("ready")
	poll := nextTimer(300 * time.Millisecond)
	change := func(stamp int64) timer {
		t.Helper()
		snapshots <- map[string]FileStamp{"Sources/main.swift": {Size: stamp}}
		poll.tick <- time.Now()
		event("changed")
		debounce := nextTimer(400 * time.Millisecond)
		poll = nextTimer(300 * time.Millisecond)
		return debounce
	}
	stale := change(1)
	current := change(2)
	stale.tick <- time.Now()
	current.tick <- time.Now()
	if got := receive(t, builds); !reflect.DeepEqual(got, []string{"Sources/main.swift"}) {
		t.Fatalf("build files: %v", got)
	}
	next := change(3)
	next.tick <- time.Now()
	// A poll is a deterministic barrier: the first build is still blocked.
	snapshots <- map[string]FileStamp{"Sources/main.swift": {Size: 3}}
	poll.tick <- time.Now()
	poll = nextTimer(300 * time.Millisecond)
	select {
	case <-builds:
		t.Fatal("overlapping builds")
	default:
	}
	results <- errors.New("compiler failed")
	if got := event("error"); got.Error != "compiler failed" {
		t.Fatalf("error event: %+v", got)
	}
	receive(t, builds)
	results <- nil
	event("built")
	final := change(4)
	final.tick <- time.Now()
	receive(t, builds)
	cancel()
	if err := receive(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestPreviewDryRunAndSnapshotErrors(t *testing.T) {
	var events []PreviewEvent
	err := PreviewLoop(context.Background(), PreviewOptions{DryRun: true, OnEvent: func(e PreviewEvent) { events = append(events, e) }}, nil)
	if err != nil || len(events) != 1 || events[0].Kind != "ready" || !strings.Contains(events[0].Message, "project.yml") {
		t.Fatalf("dry run: %+v, %v", events, err)
	}
	sentinel := errors.New("snapshot failed")
	err = PreviewLoop(context.Background(), PreviewOptions{Snapshot: func(string) (map[string]FileStamp, error) { return nil, sentinel }}, func(context.Context, []string) error { return nil })
	if !errors.Is(err, sentinel) {
		t.Fatalf("initial snapshot error: %v", err)
	}
}

func TestSnapshotTreeSwiftPMAndCustomTargets(t *testing.T) {
	dir := t.TempDir()
	included := []string{
		"TorisExam.swiftpm/Package.swift",
		"TorisExam.swiftpm/ContentView.swift",
		"TorisExam.swiftpm/Assets.xcassets/AccentColor.colorset/Contents.json",
		"MyAppWidget/WidgetView.swift",
	}
	excluded := []string{
		"ignore.txt",
		"buildServer.json",
		".swiftpm/cache.json",
		".git/HEAD",
		"DerivedData/a.swift",
		".build/a.swift",
		"App.xcodeproj/project.pbxproj",
	}
	for _, rel := range append(append([]string{}, included...), excluded...) {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(rel), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := SnapshotTree(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range included {
		if _, ok := snap[rel]; !ok {
			t.Errorf("expected SnapshotTree to track %s (got keys: %v)", rel, snap)
		}
	}
	for _, rel := range excluded {
		if _, ok := snap[rel]; ok {
			t.Errorf("expected SnapshotTree to ignore %s", rel)
		}
	}
}

func TestPreviewLoopInitialBuildAndScreenshot(t *testing.T) {
	events := make(chan PreviewEvent, 10)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := PreviewOptions{
		InitialBuild: true,
		Snapshot:     func(string) (map[string]FileStamp, error) { return map[string]FileStamp{}, nil },
		After:        func(time.Duration) <-chan time.Time { return make(chan time.Time) },
		AfterBuild:   func(context.Context) (string, error) { return "/tmp/preview.png", nil },
		OnEvent:      func(e PreviewEvent) { events <- e },
	}
	done := make(chan error, 1)
	go func() {
		done <- PreviewLoop(ctx, opts, func(context.Context, []string) error { return nil })
	}()
	if got := receive(t, events); got.Kind != "ready" {
		t.Fatalf("expected ready event, got %+v", got)
	}
	if got := receive(t, events); got.Kind != "changed" || !reflect.DeepEqual(got.Changed, []string{"initial"}) {
		t.Fatalf("expected initial changed event, got %+v", got)
	}
	if got := receive(t, events); got.Kind != "built" || got.Screenshot != "/tmp/preview.png" {
		t.Fatalf("expected built event with screenshot, got %+v", got)
	}
	cancel()
	if err := receive(t, done); err != nil {
		t.Fatal(err)
	}
}
