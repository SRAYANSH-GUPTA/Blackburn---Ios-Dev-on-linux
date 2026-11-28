package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"blackburn/internal/config"
	"blackburn/internal/nativedx"
	"blackburn/internal/xcodefree"
)

// Protocol transports need separate input/output streams; Runner captures output.
func (a *App) proxyGuest(ctx context.Context, argv []string, local, remote string, dap bool) error {
	if len(argv) == 0 {
		return fail("INVALID_ARGUMENT", "invalid SSH endpoint", 2)
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = a.Env
	cmd.Stderr = a.Err
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	proxy := nativedx.ProxyLSP
	if dap {
		proxy = nativedx.ProxyDAP
	}
	reader := a.In
	if reader == nil {
		reader = strings.NewReader("")
	}
	err = proxy(ctx, reader, a.Out, out, in, local, remote)
	_ = cmd.Process.Kill()
	waitErr := cmd.Wait()
	if err != nil {
		return err
	}
	var exit *exec.ExitError
	if errors.As(waitErr, &exit) && exit.ProcessState.ExitCode() == -1 {
		return nil
	}
	return waitErr
}

func (a *App) devx(c config.Config, op string, args []string) error {
	dir, scheme, udid, bundle, shotOut := ".", "", "", "", ""
	dry, asJSON, writeBSP, launch, proxy, once, initial := false, false, false, false, false, false, false
	hotReload := true
	pid := 0
	poll, debounce := 300*time.Millisecond, 400*time.Millisecond
	f, err := pipelineParse(op, args, func(f *flag.FlagSet) {
		f.StringVar(&dir, "dir", dir, "project")
		f.BoolVar(&dry, "dry-run", false, "plan only")
		f.BoolVar(&asJSON, "json", false, "JSON output")
		if op != "debug" {
			f.StringVar(&scheme, "scheme", "", "scheme")
		}
		switch op {
		case "lsp":
			f.BoolVar(&writeBSP, "write-bsp", false, "write buildServer.json and exit")
		case "debug":
			f.StringVar(&bundle, "bundle-id", "", "bundle ID")
			f.StringVar(&udid, "udid", "", "simulator")
			f.IntVar(&pid, "pid", 0, "process ID")
			f.BoolVar(&launch, "launch", false, "launch waiting for debugger")
			f.BoolVar(&proxy, "proxy", false, "stdio DAP proxy")
		case "preview":
			f.BoolVar(&hotReload, "hot-reload", true, "single-file Swift hot reload with rebuild fallback")
			f.StringVar(&udid, "udid", "", "simulator")
			f.BoolVar(&once, "once", false, "build once")
			f.BoolVar(&initial, "initial", false, "run an initial build immediately")
			f.StringVar(&shotOut, "shot-out", "", "write simulator PNG screenshot after each build")
			f.DurationVar(&poll, "poll", poll, "poll interval")
			f.DurationVar(&debounce, "debounce", debounce, "debounce interval")
		}
	})
	if err != nil {
		return err
	}
	if f.NArg() != 0 || pid < 0 || poll <= 0 || debounce <= 0 {
		return fail("INVALID_ARGUMENT", "invalid developer arguments", 2)
	}
	if shotOut != "" {
		if strings.HasPrefix(shotOut, "-") || strings.ContainsRune(shotOut, '\x00') {
			return fail("INVALID_ARGUMENT", "invalid --shot-out path", 2)
		}
		shotOut, err = filepath.Abs(shotOut)
		if err != nil {
			return err
		}
	}
	if op == "debug" {
		if launch && (bundle == "" || pid != 0) {
			return fail("INVALID_ARGUMENT", "--launch requires --bundle-id and excludes --pid", 2)
		}
		if !launch && !proxy && pid == 0 {
			return fail("INVALID_ARGUMENT", "provide --launch, --pid or --proxy", 2)
		}
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if _, err = nativeProject(dir); err != nil {
		return fail("INVALID_ARGUMENT", err.Error(), 2)
	}
	_, _, ep, err := a.pipelineEndpoint(c, "")
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	remote, err := nativedx.RemoteWorkspacePath(dir, "")
	if err != nil {
		return err
	}
	// Resolve HOME only when a transport needs an absolute guest path.
	if !dry && !(op == "lsp" && writeBSP) && op != "preview" {
		home, e := a.ssh(ep, `printf '%s' "$HOME"`)
		if e != nil {
			return e
		}
		home = strings.TrimSpace(home)
		if !filepath.IsAbs(home) || strings.ContainsAny(home, "\r\n\x00") {
			return fail("OPERATION_FAILED", "invalid guest HOME", 5)
		}
		remote, err = nativedx.RemoteWorkspacePath(dir, home)
		if err != nil {
			return err
		}
	}
	result := map[string]any{"schema_version": 1, "dry_run": dry, "project": dir, "guest_workspace": remote, "scheme": scheme}
	switch op {
	case "lsp":
		result["command"] = nativedx.GuestLSPCommand(ep, remote)
		if dry {
			result["build_server"] = filepath.Join(dir, "buildServer.json")
			return a.pipelineResult(result, nil, asJSON)
		}
		if writeBSP {
			path, e := nativedx.GenerateBuildServerJSON(dir, remote, scheme)
			result["build_server"] = path
			return a.pipelineResult(result, e, asJSON)
		}
		return a.proxyGuest(ctx, nativedx.GuestLSPCommand(ep, remote), dir, remote, false)
	case "debug":
		if launch {
			udid, err = a.pipelineUDIDFor(ep, udid, dir)
			if err != nil {
				if !dry {
					return err
				}
				udid = "booted"
			}
		}
		result["command"] = nativedx.GuestDAPCommand(ep)
		result["pid"] = pid
		result["bundle_id"] = bundle
		result["udid"] = udid
		result["launch"] = launch
		if dry {
			return a.pipelineResult(result, nil, asJSON)
		}
		if launch {
			pid, err = nativedx.LaunchWaitForDebugger(ctx, nativedx.Runner(a.Run), a.Env, ep, udid, bundle)
			if err != nil {
				return err
			}
			result["pid"] = pid
		}
		// The DAP client supplies attach/launch requests, including PID, over stdio.
		if proxy {
			return a.proxyGuest(ctx, nativedx.GuestDAPCommand(ep), dir, remote, true)
		}
		return a.pipelineResult(result, nil, asJSON)
	case "preview":
		udid, err = a.pipelineUDIDFor(ep, udid, dir)
		if err != nil {
			if !dry {
				return err
			}
			udid = "booted"
		}
		if !dry {
			s, e := a.session()
			if e != nil {
				return e
			}
			s.Endpoint = ep
			releaseHolder := a.registerSimHolder(&s, udid)
			defer releaseHolder()
		}
		options := xcodefree.BuildOptions{Scheme: scheme, UDID: udid, DryRun: dry}
		if once || dry {
			v, e := a.nativeClient().Build(ctx, dir, ep, options)
			if e == nil && !dry && shotOut != "" {
				_, e = a.capturePreviewShot(ctx, ep, udid, shotOut)
			}
			return a.pipelineResult(v, e, asJSON)
		}
		session, e := newPreviewSession(a, dir, ep, options, hotReload)
		if e != nil {
			return e
		}
		defer session.close()
		var afterBuild func(context.Context, nativedx.PreviewBuildResult) (string, error)
		if shotOut != "" {
			afterBuild = func(ctx context.Context, r nativedx.PreviewBuildResult) (string, error) {
				settle := previewShotSettle
				if r.Mode == "hot-reload" {
					settle = previewHotReloadSettle
				}
				return a.capturePreviewShotWithControl(ctx, ep, udid, shotOut, session.controlPath, settle)
			}
		}
		return nativedx.PreviewLoop(ctx, nativedx.PreviewOptions{
			Dir: session.dir, Scheme: scheme, UDID: udid,
			PollInterval: poll, Debounce: debounce,
			InitialBuild:         initial,
			BuildDetail:          session.build,
			AfterBuildWithResult: afterBuild,
			OnEvent: func(v nativedx.PreviewEvent) {
				if asJSON {
					a.json(v)
				} else {
					fmt.Fprintf(a.Out, "%s: %s %s\n", v.Kind, v.Message, v.Error)
				}
			},
		}, nil)
	}
	return fail("INVALID_ARGUMENT", "unknown developer command", 2)
}

var previewShotSettle = 700 * time.Millisecond
var previewHotReloadSettle = 150 * time.Millisecond

func (a *App) capturePreviewShot(ctx context.Context, ep config.Endpoint, udid, shotOut string) (string, error) {
	return a.capturePreviewShotWithControl(ctx, ep, udid, shotOut, "", previewShotSettle)
}
func (a *App) capturePreviewShotWithControl(ctx context.Context, ep config.Endpoint, udid, shotOut, controlPath string, settle time.Duration) (string, error) {
	if settle > 0 {
		timer := time.NewTimer(settle)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
	remoteTmp := fmt.Sprintf("/tmp/blackburn-preview-%d.png", time.Now().UnixNano())
	cmd := fmt.Sprintf(
		"xcrun simctl io %s screenshot --type=png %s >/dev/null 2>&1 && base64 < %s; rc=$?; rm -f %s; exit $rc",
		quote(udid), quote(remoteTmp), quote(remoteTmp), quote(remoteTmp),
	)
	out, err := a.Run(ctx, xcodefree.SSHArgs(ep, controlPath, cmd), a.Env)
	if err != nil {
		return "", err
	}
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, out)
	raw, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return "", fmt.Errorf("decode simulator screenshot: %w", err)
	}
	if len(raw) < 8 {
		return "", fmt.Errorf("simulator screenshot is empty")
	}
	if err := os.MkdirAll(filepath.Dir(shotOut), 0700); err != nil {
		return "", err
	}
	if err := config.Atomic(shotOut, raw); err != nil {
		return "", err
	}
	return shotOut, nil
}
