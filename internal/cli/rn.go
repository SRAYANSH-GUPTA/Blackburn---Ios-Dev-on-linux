package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"blackburn/internal/config"
	"blackburn/internal/ide"
	"blackburn/internal/rn"
)

func (a *App) rnPipeline() rn.Pipeline {
	return rn.Pipeline{Run: a.Run, Env: a.Env, StateDir: a.StateDir}
}
func (a *App) metroManager() rn.MetroManager {
	return rn.MetroManager{StateDir: a.StateDir, StartProc: func(dir string, env []string, log string, args []string) (int, error) {
		f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		cmd.Env = append(append([]string{}, a.Env...), env...)
		cmd.Stdout = f
		cmd.Stderr = f
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err = cmd.Start(); err != nil {
			return 0, err
		}
		go func() { _ = cmd.Wait() }()
		return cmd.Process.Pid, nil
	}}
}

func (a *App) ensurePipelineSimulator(c config.Config, mode, dir string) (Session, error) {
	m, p, ep, err := a.pipelineEndpoint(c, mode)
	if err != nil {
		return Session{}, err
	}
	unlock, err := a.lock()
	if err != nil {
		return Session{}, err
	}
	defer unlock()
	originalRun := a.Run
	originalOut := a.Out
	a.Run = func(ctx context.Context, argv, env []string) (string, error) {
		return originalRun(ctx, append([]string{"env", "-C", dir}, argv...), env)
	}
	a.Out = a.Err
	defer func() { a.Run = originalRun; a.Out = originalOut }()
	s, err := a.session()
	if err != nil {
		return s, err
	}
	if err = a.up(m, p, ep, s); err != nil {
		return s, err
	}
	s, err = a.session()
	if err != nil {
		return s, err
	}
	if err = a.simFor(context.Background(), &s, []string{"up"}, dir); err != nil {
		return s, err
	}
	_, err = a.ssh(ep, "xcrun simctl bootstatus "+quote(s.DeviceFor(dir))+" -b")
	return s, err
}
func (a *App) pipelineUDID(ep config.Endpoint, explicit string) (string, error) {
	return a.pipelineUDIDFor(ep, explicit, "")
}
func (a *App) pipelineUDIDFor(ep config.Endpoint, explicit, dir string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	s, err := a.session()
	if err != nil {
		return "", err
	}
	if s.DeviceFor(dir) != "" && s.Stage != "STOPPED" && s.Endpoint.SSH == ep.SSH {
		return s.DeviceFor(dir), nil
	}
	return "", fail("SIMULATOR_REQUIRED", "no leased simulator; use --udid or run blackburn sim up", 3)
}
func (a *App) reactNative(c config.Config, args []string) error {
	if len(args) == 0 {
		return fail("INVALID_ARGUMENT", "usage: rn info|prebuild|metro|build|run", 2)
	}
	op := args[0]
	args = args[1:]
	metroOp := ""
	switch op {
	case "info", "prebuild", "build", "run":
	case "metro":
		if len(args) == 0 {
			return fail("INVALID_ARGUMENT", "usage: rn metro start|stop|status", 2)
		}
		metroOp = args[0]
		args = args[1:]
		if metroOp != "start" && metroOp != "stop" && metroOp != "status" {
			return fail("INVALID_ARGUMENT", "unknown Metro command", 2)
		}
	default:
		return fail("INVALID_ARGUMENT", "unknown rn command "+op, 2)
	}
	dir, mode, variant := ".", "", "debug"
	asJSON, dry, clean, pods, source, expo, reset, noMetro := false, false, false, false, false, false, false, false
	o := rn.BuildOptions{Configuration: "Debug", Target: "simulator", MetroPort: 8101}
	f, err := pipelineParse("rn "+op, args, func(f *flag.FlagSet) {
		f.StringVar(&dir, "dir", dir, "project")
		f.BoolVar(&asJSON, "json", false, "JSON output")
		if op != "info" {
			f.StringVar(&mode, "mode", "", "preset")
		}
		if op == "prebuild" || op == "build" || op == "run" {
			f.BoolVar(&dry, "dry-run", false, "plan only")
			f.BoolVar(&source, "rn-from-source", false, "build RN from source")
		}
		if op == "prebuild" {
			f.BoolVar(&clean, "clean", false, "clean prebuild")
			f.BoolVar(&pods, "pods", false, "install pods")
		}
		if op == "build" {
			f.StringVar(&o.Configuration, "configuration", "Debug", "configuration")
			f.StringVar(&o.Target, "target", "simulator", "target")
			f.StringVar(&o.Scheme, "scheme", "", "scheme")
			f.StringVar(&o.Xcconfig, "xcconfig", "", "xcconfig")
			f.StringVar(&o.UDID, "udid", "", "simulator")
		}
		if op == "build" || op == "run" || op == "metro" {
			f.IntVar(&o.MetroPort, "port", 8101, "Metro port")
		}
		if op == "run" {
			f.StringVar(&variant, "variant", "debug", "debug|release|expo-go")
			f.BoolVar(&noMetro, "no-metro", false, "skip Metro")
		}
		if op == "metro" {
			f.BoolVar(&expo, "expo-go", false, "Expo Go")
			f.BoolVar(&reset, "reset-cache", false, "reset cache")
		}
	})
	if err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fail("INVALID_ARGUMENT", "unexpected rn arguments", 2)
	}
	if o.MetroPort < 1 || o.MetroPort > 65535 {
		return fail("INVALID_ARGUMENT", "port must be 1–65535", 2)
	}
	if o.Configuration != "Debug" && o.Configuration != "Release" {
		return fail("INVALID_ARGUMENT", "configuration must be Debug or Release", 2)
	}
	if o.Target != "simulator" && o.Target != "device" {
		return fail("INVALID_ARGUMENT", "target must be simulator or device", 2)
	}
	if op == "run" && variant != "debug" && variant != "release" && variant != "expo-go" {
		return fail("INVALID_ARGUMENT", "variant must be debug, release or expo-go", 2)
	}
	info, err := rn.Detect(dir)
	if err != nil {
		return pipelineError(err)
	}
	if op == "info" {
		return a.pipelineResult(info, nil, asJSON)
	}
	_, _, ep, err := a.pipelineEndpoint(c, mode)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.longTimeout())
	defer cancel()
	pipeline := a.rnPipeline()
	if op == "prebuild" {
		v, e := pipeline.Prebuild(ctx, info, ep.SSH, rn.PrebuildOptions{Clean: clean, Pods: pods, RNFromSource: source, DryRun: dry})
		return a.pipelineResult(v, e, asJSON)
	}
	if op == "metro" {
		manager := a.metroManager()
		switch metroOp {
		case "start":
			v, e := manager.Start(ctx, info, ep.SSH, o.MetroPort, expo, reset)
			return a.pipelineResult(v, e, asJSON)
		case "stop":
			err := manager.Stop(ctx, info)
			return a.pipelineResult(map[string]any{"stopped": err == nil}, err, asJSON)
		default:
			v, e := manager.Status(ctx, info)
			return a.pipelineResult(v, e, asJSON)
		}
	}
	o.DryRun = dry
	o.RNFromSource = source
	if op == "run" {
		if dry {
			o.UDID = ide.UDIDToken
		}
		if variant == "release" {
			o.Configuration = "Release"
		}
		if variant == "expo-go" && info.ExpoVersion == "" {
			return fail("INVALID_ARGUMENT", "expo-go requires an Expo project", 2)
		}
		if !dry {
			s, e := a.ensurePipelineSimulator(c, mode, info.Dir)
			if e != nil {
				return e
			}
			o.UDID = s.DeviceFor(info.Dir)
			if variant != "release" && !noMetro {
				_, e = a.metroManager().Start(ctx, info, ep.SSH, o.MetroPort, variant == "expo-go", false)
				if e != nil {
					return e
				}
			}
		}
		if variant == "expo-go" {
			url := "exp://127.0.0.1:" + strconv.Itoa(o.MetroPort)
			command := "xcrun simctl openurl " + quote(o.UDID) + " " + quote(url)
			if dry {
				return a.pipelineResult(map[string]any{"schema_version": 1, "dry_run": true, "steps": []string{"ensure VM and simulator lease", "start Metro and reverse tunnel unless --no-metro", command}}, nil, asJSON)
			}
			out, e := a.ssh(ep, command)
			return a.pipelineResult(map[string]any{"device": o.UDID, "url": url, "output": out}, e, asJSON)
		}
	}
	v, e := pipeline.Build(ctx, info, ep.SSH, o)
	if op == "run" && dry && e == nil {
		steps := []string{"ensure VM and simulator lease"}
		commands := [][]string{}
		if variant != "release" && !noMetro {
			steps = append(steps, "start Metro and reverse tunnel")
			commands = append(commands, rn.StartCommand(info, o.MetroPort, false, false), rn.TunnelCommand(ep.SSH, o.MetroPort))
		}
		steps = append(steps, "build, install and launch on leased simulator")
		return a.pipelineResult(map[string]any{"schema_version": 1, "dry_run": true, "steps": steps, "metro_commands": commands, "build": v}, nil, asJSON)
	}
	return a.pipelineResult(v, e, asJSON)
}

func (a *App) flutterBuild(dir, target, configuration, udid string, ep config.Endpoint, dry, asJSON bool) error {
	argv := []string{filepath.Join(a.Root, "bin", "xcross"), "flutter", "build", "--target-platform", target}
	if configuration == "Release" {
		argv = append(argv, "--release")
	} else {
		argv = append(argv, "--debug")
	}
	if udid != "" {
		argv = append(argv, "--udid", udid)
	}
	if dry {
		return a.pipelineResult(map[string]any{"schema_version": 1, "dry_run": true, "command": argv}, nil, asJSON)
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.longTimeout())
	defer cancel()
	env := append(append([]string{}, a.Env...), "XCROSS=true", "XCROSS_SIMULATOR_HOST="+ep.SSH)
	if ep.Architecture != "auto" {
		env = append(env, "XCROSS_SIMULATOR_ARCH="+ep.Architecture)
	}
	out, err := a.Run(ctx, append([]string{"env", "-C", dir}, argv...), env)
	if asJSON {
		return a.pipelineResult(map[string]any{"output": out}, err, true)
	}
	fmt.Fprint(a.Out, out)
	return err
}
