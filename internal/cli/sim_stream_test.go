package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackburn/internal/nativedx"
)

func TestSimStreamAssetCache(t *testing.T) {
	for _, tc := range []struct {
		name        string
		cacheStatus string
		wantSync    bool
	}{
		{name: "absent marker", cacheStatus: "sync", wantSync: true},
		{name: "cached marker", cacheStatus: "cached"},
		{name: "mismatched marker", cacheStatus: "sync", wantSync: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, calls := testApp(t)
			fakeBin := t.TempDir()
			streamLog := filepath.Join(t.TempDir(), "stream-command.log")
			ssh := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + quote(streamLog) + "\nexit 0\n"
			if err := os.WriteFile(filepath.Join(fakeBin, "ssh"), []byte(ssh), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

			var remoteCommands []string
			a.Run = func(_ context.Context, args, _ []string) (string, error) {
				*calls = append(*calls, append([]string(nil), args...))
				command := args[len(args)-1]
				remoteCommands = append(remoteCommands, command)
				switch {
				case strings.Contains(command, `printf '%s' "$HOME"`):
					return "/Users/test\x00" + tc.cacheStatus, nil
				case strings.Contains(command, "ensure-streamer"):
					return `{"ok":true}`, nil
				default:
					return "", nil
				}
			}

			if exit := a.Main([]string{"sim", "stream", "--udid=SIM-1"}); exit != 0 {
				t.Fatal("stream failed:", exit, a.Err)
			}

			probe := remoteCommands[0]
			version := nativedx.AssetsVersion()
			assetsPath := ".blackburn/hotreload/" + version
			if !strings.Contains(probe, quote(version)) || !strings.Contains(probe, quote(assetsPath+"/.blackburn-assets-version")) {
				t.Fatalf("cache probe did not check version marker: %s", probe)
			}
			for name := range nativedx.EmbeddedAssets() {
				if !strings.Contains(probe, quote(assetsPath+"/"+name)) {
					t.Fatalf("cache probe did not check asset %s: %s", name, probe)
				}
			}

			var syncCommand string
			for _, command := range remoteCommands {
				if strings.Contains(command, "/usr/bin/base64 -D") {
					syncCommand = command
				}
			}
			if tc.wantSync {
				assets := nativedx.EmbeddedAssets()
				if syncCommand == "" || strings.Count(syncCommand, "/usr/bin/base64 -D") != len(assets) {
					t.Fatalf("expected all %d assets to be uploaded; commands: %v", len(assets), remoteCommands)
				}
				markerWrite := "printf '%s' " + quote(version) + " > "
				if index := strings.Index(syncCommand, markerWrite); index < 0 || index < strings.LastIndex(syncCommand, "/usr/bin/base64 -D") || !strings.Contains(syncCommand[index:], "mv -f") {
					t.Fatalf("version marker must be written and moved after assets: %s", syncCommand)
				}
			} else if syncCommand != "" {
				t.Fatalf("cached assets were uploaded: %s", syncCommand)
			}

			ensureIndex := -1
			for i, command := range remoteCommands {
				if strings.Contains(command, "ensure-streamer") {
					ensureIndex = i
				}
			}
			if ensureIndex < 0 {
				t.Fatal("ensure-streamer was not called", remoteCommands)
			}
			streamCommand, err := os.ReadFile(streamLog)
			if err != nil {
				t.Fatal("stream SSH command was not executed:", err)
			}
			if !strings.Contains(string(streamCommand), "blackburn-sim-stream") || !strings.Contains(string(streamCommand), "--udid 'SIM-1'") {
				t.Fatalf("unexpected stream command: %s", streamCommand)
			}
		})
	}
}
