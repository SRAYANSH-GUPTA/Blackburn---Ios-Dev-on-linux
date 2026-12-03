package cli

import (
	"blackburn/internal/config"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSimulatorInteractionValidation(t *testing.T) {
	for _, args := range [][]string{
		{"stream", "--port=6082"}, {"stream", "extra"}, {"stream", "--fps=0"}, {"stream", "--max-width=50"}, {"stream", "--quality=10"},
		{"stream", "--fps=31"}, {"stream", "--max-width=1201"}, {"stream", "--quality=96"},
		{"touch", "NaN", "1"}, {"touch", "-1", "1"}, {"touch", "1"}, {"touch", "1", "Infinity"}, {"tap", "--evil"}, {"key"}, {"key", "escape"}, {"text", ""}, {"text", strings.Repeat("x", 4097)}, {"tap", strings.Repeat("x", 1025)},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			a, _, calls := testApp(t)
			if exit := a.Main(append([]string{"sim"}, args...)); exit != 2 {
				t.Fatal(exit, a.Err)
			}
			if len(*calls) != 0 {
				t.Fatal("provider invoked for invalid command", *calls)
			}
		})
	}
}
func TestSimulatorInteractionsUseLeasedDevice(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"touch", "12", "34"}, "'press' '12.000' '34.000'"},
		{[]string{"tap", "label=Save"}, "'click' 'label=Save'"},
		{[]string{"key", "home"}, "'home'"},
		{[]string{"key", "return"}, "'type' '\n'"},
		{[]string{"key", "backspace"}, "'type' '\b'"},
		{[]string{"key", "tab"}, "'type' '\t'"},
		{[]string{"key", "Z"}, "'type' 'Z'"},
		{[]string{"text", "hello world"}, "'type' 'hello world'"},
	} {
		a, _, calls := testApp(t)
		c := config.Defaults()
		s := Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"], Device: "SIM-1", Stage: "SIM_READY"}
		if err := a.save(s); err != nil {
			t.Fatal(err)
		}
		if _, err := a.simManager(s, "", false).Up(context.Background()); err != nil {
			t.Fatal(err)
		}
		*calls = nil
		if exit := a.Main(append([]string{"sim"}, tc.args...)); exit != 0 {
			t.Fatal(exit, a.Err)
		}
		if len(*calls) != 1 || !strings.HasSuffix(strings.Join((*calls)[0], " "), tc.want) {
			t.Fatal(*calls)
		}
	}
}
func TestSimulatorInteractionRequiresLease(t *testing.T) {
	for _, stage := range []string{"", "STOPPED"} {
		a, _, calls := testApp(t)
		if stage != "" {
			c := config.Defaults()
			if err := a.save(Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"], Device: "SIM-1", Stage: stage}); err != nil {
				t.Fatal(err)
			}
		}
		if exit := a.Main([]string{"sim", "touch", "1", "2"}); exit != 3 {
			t.Fatal(exit, a.Err)
		}
		if len(*calls) != 0 {
			t.Fatal("provider invoked without lease", *calls)
		}
	}
}

func TestSimulatorStreamDryRun(t *testing.T) {
	for _, udid := range []string{"", "SIM-1"} {
		a, out, calls := testApp(t)
		args := []string{"sim", "stream", "--dry-run", "--json"}
		if udid != "" {
			args = append(args, "--udid="+udid)
		}
		if exit := a.Main(args); exit != 0 {
			t.Fatal(exit, a.Err)
		}
		var result struct {
			DryRun   bool   `json:"dry_run"`
			UDID     string `json:"udid"`
			FPS      int    `json:"fps"`
			MaxWidth int    `json:"max_width"`
			Quality  int    `json:"quality"`
			Command  string `json:"command"`
		}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if udid == "" {
			udid = "booted"
		}
		if !result.DryRun || result.UDID != udid || result.FPS != 24 || result.MaxWidth != 420 || result.Quality != 75 || !strings.Contains(result.Command, "blackburn-sim-stream") {
			t.Fatal(result)
		}
		if len(*calls) != 0 {
			t.Fatal(*calls)
		}
	}
}

// The helper substitutes for SSH and proves that the stream keeps both pipes raw.
func TestSimulatorStreamSSHHelper(t *testing.T) {
	if os.Getenv("BLACKBURN_STREAM_HELPER") != "1" {
		return
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil || string(input) != "PING\nTAP 0.5 0.5\n" {
		os.Exit(2)
	}
	_, _ = os.Stdout.Write([]byte("FRAME 4 1 1 1 1\n\xff\xd8\xff\xd9"))
	os.Exit(0)
}

func TestSimulatorStreamTransport(t *testing.T) {
	a, out, calls := testApp(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\nexec "+quote(os.Args[0])+" -test.run=^TestSimulatorStreamSSHHelper$\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	a.Env = append(a.Env, "BLACKBURN_STREAM_HELPER=1")
	a.In = strings.NewReader("PING\nTAP 0.5 0.5\n")
	a.Run = func(_ context.Context, args, _ []string) (string, error) {
		*calls = append(*calls, args)
		// Stream dispatch released the operation lock before any SSH setup.
		unlock, err := a.lock()
		if err != nil {
			t.Fatal(err)
		}
		unlock()
		command := args[len(args)-1]
		if strings.Contains(command, `printf '%s' "$HOME"`) {
			return "/Users/test", nil
		}
		if strings.Contains(command, "ensure-streamer") {
			return `{"ok":true}`, nil
		}
		return "", nil
	}
	if exit := a.Main([]string{"sim", "stream", "--udid=SIM-1"}); exit != 0 {
		t.Fatal(exit, a.Err)
	}
	if out.String() != "FRAME 4 1 1 1 1\n\xff\xd8\xff\xd9" {
		t.Fatalf("protocol changed: %q", out.String())
	}
	if len(*calls) != 4 || !strings.Contains(strings.Join((*calls)[1], " "), "BlackburnSimStream.swift") || !strings.Contains(strings.Join((*calls)[3], " "), "-O exit") {
		t.Fatal(*calls)
	}
}

func TestSimulatorStreamRequiresMacAndLease(t *testing.T) {
	a, _, calls := testApp(t)
	if err := a.simStream(&Session{Endpoint: config.Endpoint{Provider: "direct-ios"}}, []string{"--dry-run"}); err == nil {
		t.Fatal("direct iOS accepted")
	}
	if exit := a.Main([]string{"sim", "stream"}); exit != 3 {
		t.Fatal(exit, a.Err)
	}
	if len(*calls) != 0 {
		t.Fatal(*calls)
	}
}

func TestSimulatorStreamSetupFailure(t *testing.T) {
	for _, response := range []string{`{"ok":false,"error":"Swift compile failed"}`, `invalid JSON`} {
		a, out, calls := testApp(t)
		a.Run = func(_ context.Context, args, _ []string) (string, error) {
			*calls = append(*calls, args)
			if strings.Contains(args[len(args)-1], `printf '%s' "$HOME"`) {
				return "/Users/test", nil
			}
			if strings.Contains(args[len(args)-1], "ensure-streamer") {
				return response, nil
			}
			return "", nil
		}
		if exit := a.Main([]string{"sim", "stream", "--udid=SIM-1"}); exit == 0 {
			t.Fatal("setup failure accepted")
		}
		if out.Len() != 0 || len(*calls) != 4 {
			t.Fatal(out.String(), *calls)
		}
	}
}
