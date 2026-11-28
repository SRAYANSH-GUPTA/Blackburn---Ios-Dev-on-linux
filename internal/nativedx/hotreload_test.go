package nativedx

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHotReloadFingerprint(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("project.yml", "name: Test")
	write("Sources/View.swift", "old")
	write("Config/App.xcconfig", "A = 1")
	fingerprint := func() string {
		t.Helper()
		snap, err := SnapshotTree(dir)
		if err != nil {
			t.Fatal(err)
		}
		hash, err := XcodegenFingerprint(dir, snap)
		if err != nil {
			t.Fatal(err)
		}
		return hash
	}
	before := fingerprint()
	write("Sources/View.swift", "a longer body")
	if fingerprint() != before {
		t.Fatal("body changed graph")
	}
	write("Sources/Added.swift", "new")
	if fingerprint() == before {
		t.Fatal("addition did not change graph")
	}
	if err := os.Remove(filepath.Join(dir, "Sources/Added.swift")); err != nil {
		t.Fatal(err)
	}
	if fingerprint() != before {
		t.Fatal("deletion did not restore graph")
	}
	write("project.yml", "name: Other")
	if fingerprint() == before {
		t.Fatal("project change ignored")
	}
	before = fingerprint()
	write("Config/App.xcconfig", "A = 2")
	if fingerprint() == before {
		t.Fatal("config change ignored")
	}
	if len(AssetsVersion()) != 64 || len(EmbeddedAssets()) != 5 {
		t.Fatal("invalid assets")
	}
	a := EmbeddedAssets()
	a["blackburn_fishhook.h"][0] = 0
	if EmbeddedAssets()["blackburn_fishhook.h"][0] == 0 {
		t.Fatal("shared mutable assets")
	}
}
func TestClassifyHotReload(t *testing.T) {
	base := "import SwiftUI\nstruct ContentView: View {\n var label = \"old\"\n var body: some View {\n Text(\"Hello\").padding()\n }\n func value() -> Int {\n return 1\n }\n}\n"
	tests := []struct{ name, from, to, reason string }{
		{"body", "Hello", "World", ""},
		{"modifier", ".padding()", ".padding(20)", ""},
		{"function body", "return 1", "return 2", ""},
		{"comment", " Text(", " // ignored\n Text(", ""},
		{"stored addition", " var body", " var count = 1\n var body", "stored_property_changed"},
		{"stored value", "label = \"old\"", "label = \"new\"", "stored_property_changed"},
		{"state", " var body", " @State var count = 1\n var body", "stored_property_changed"},
		{"conformance", "ContentView: View", "ContentView: View, Equatable", "type_declaration_changed"},
		{"signature", "value()", "value(count: Int)", "signature_changed"},
		{"import", "import SwiftUI", "import UIKit", "import_changed"},
		{"entry", "struct ContentView", "@main\nstruct ContentView", "entrypoint_changed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			curr := stringsReplace(base, tt.from, tt.to)
			ok, reason := ClassifyHotReload([]string{"View.swift"}, map[string]string{"View.swift": base}, map[string]string{"View.swift": curr})
			if ok != (tt.reason == "") || reason != tt.reason {
				t.Fatalf("got %v %s, want %s", ok, reason, tt.reason)
			}
		})
	}
	for _, tt := range []struct {
		changed    []string
		prev, curr map[string]string
		reason     string
	}{
		{nil, nil, nil, "non_swift_change"},
		{[]string{"project.yml"}, nil, nil, "non_swift_change"},
		{[]string{"View.swift"}, nil, map[string]string{"View.swift": base}, "file_added_or_removed"},
		{[]string{"View.swift"}, map[string]string{"View.swift": base}, nil, "file_added_or_removed"},
	} {
		ok, reason := ClassifyHotReload(tt.changed, tt.prev, tt.curr)
		if ok || reason != tt.reason {
			t.Fatal(ok, reason)
		}
	}
}
func stringsReplace(s, from, to string) string { return strings.Replace(s, from, to, 1) }

func TestPreviewBuildDetail(t *testing.T) {
	for _, mode := range []string{"hot-reload", "rebuild"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			events := make(chan PreviewEvent, 10)
			done := make(chan error, 1)
			go func() {
				done <- PreviewLoop(ctx, PreviewOptions{
					InitialBuild: true, Snapshot: func(string) (map[string]FileStamp, error) { return map[string]FileStamp{}, nil },
					After: func(time.Duration) <-chan time.Time { return make(chan time.Time) },
					BuildDetail: func(context.Context, []string) PreviewBuildResult {
						return PreviewBuildResult{Mode: mode, DurationMs: 12, ReboundSymbols: 3, FallbackReason: "test", Message: "detail"}
					},
					AfterBuildWithResult: func(_ context.Context, r PreviewBuildResult) (string, error) {
						if r.Mode != mode {
							return "", fmt.Errorf("wrong mode")
						}
						return "shot.png", nil
					},
					OnEvent: func(e PreviewEvent) { events <- e },
				}, nil)
			}()
			receive(t, events)
			receive(t, events)
			e := receive(t, events)
			if e.Mode != mode || e.DurationMs != 12 || e.ReboundSymbols != 3 || e.FallbackReason != "test" || e.Message != "detail" || e.Screenshot != "shot.png" {
				t.Fatal(e)
			}
			cancel()
			if err := receive(t, done); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestClassifierInlineAndMultilineDeclarations(t *testing.T) {
	for _, tt := range []struct{ old, new, reason string }{
		{`struct V { var title = "old" }`, `struct V { var title = "new" }`, "stored_property_changed"},
		{"struct V:\n View {\n var body: some View { Text(\"old\") }\n}", "struct V:\n View, Equatable {\n var body: some View { Text(\"old\") }\n}", "type_declaration_changed"},
		{"class V {\n func f(\n x: Int\n ) -> Int { x }\n}", "class V {\n func f(\n x: String\n ) -> Int { 1 }\n}", "signature_changed"},
		{`struct V { var body: some View { Text("class Example { func test() }") } }`, `struct V { var body: some View { Text("struct Changed { func new() }") } }`, ""},
		{`struct V { var body: some View { Text(#"raw { }"#) } }`, `struct V { var body: some View { Text(#"raw { changed }"#) } }`, ""},
	} {
		ok, reason := ClassifyHotReload([]string{"View.swift"}, map[string]string{"View.swift": tt.old}, map[string]string{"View.swift": tt.new})
		if ok != (tt.reason == "") || reason != tt.reason {
			t.Fatalf("%s -> %s: %v %s", tt.old, tt.new, ok, reason)
		}
	}
}
