package cli

import (
	"blackburn/internal/config"
	"blackburn/internal/ecosystem"
	"context"
	"flag"
	"path/filepath"
)

func (a *App) ecosystem(c config.Config, op string, args []string) error {
	if len(args) == 0 {
		return fail("INVALID_ARGUMENT", "missing "+op+" subcommand", 2)
	}
	sub := args[0]
	args = args[1:]
	valid := op == "kmp" && (sub == "info" || sub == "build" || sub == "run") || op == "device" && (sub == "list" || sub == "install" || sub == "run") || op == "ci" && sub == "init"
	if !valid {
		return fail("INVALID_ARGUMENT", "unknown "+op+" subcommand", 2)
	}
	dir, scheme, configuration, framework, udid, device, artifact, bundle := ".", "", "Debug", "auto", "", "", "", ""
	asJSON, dry := false, false
	ci := ecosystem.CIOptions{}
	f, err := pipelineParse(op+" "+sub, args, func(f *flag.FlagSet) {
		f.StringVar(&dir, "dir", dir, "project")
		f.BoolVar(&asJSON, "json", false, "JSON output")
		if op != "ci" {
			f.BoolVar(&dry, "dry-run", false, "plan only")
		}
		switch op {
		case "kmp":
			f.StringVar(&scheme, "scheme", "", "scheme")
			f.StringVar(&configuration, "config", "Debug", "configuration")
			f.StringVar(&framework, "framework", "auto", "auto|kmp")
			f.StringVar(&udid, "udid", "", "simulator")
		case "device":
			f.StringVar(&device, "device", "", "device ID")
			f.StringVar(&artifact, "artifact", "", "IPA/app")
			f.StringVar(&bundle, "bundle-id", "", "bundle ID")
		case "ci":
			f.StringVar(&ci.Provider, "provider", "github-actions", "provider")
			f.StringVar(&ci.Framework, "framework", "auto", "framework")
			f.StringVar(&ci.Branch, "branch", "main", "branch")
			f.StringVar(&ci.Track, "track", "testflight", "track")
			f.BoolVar(&ci.Force, "force", false, "replace existing CI")
		}
	})
	if err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fail("INVALID_ARGUMENT", "unexpected ecosystem arguments", 2)
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if op == "ci" {
		v, e := ecosystem.GenerateCI(dir, ci)
		if e != nil {
			return fail("INVALID_ARGUMENT", e.Error(), 2)
		}
		return a.pipelineResult(v, nil, asJSON)
	}
	var info ecosystem.KMPProject
	if op == "kmp" {
		if framework != "auto" && framework != "kmp" {
			return fail("INVALID_ARGUMENT", "framework must be auto or kmp", 2)
		}
		info, err = ecosystem.DetectKMP(dir)
		if err != nil {
			return fail("INVALID_ARGUMENT", err.Error(), 2)
		}
		if sub == "info" {
			return a.pipelineResult(info, nil, asJSON)
		}
	}
	_, _, ep, err := a.pipelineEndpoint(c, "")
	if err != nil {
		return err
	}
	timeout := a.Timeout
	if op == "kmp" {
		timeout = a.longTimeout()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if op == "kmp" {
		if sub == "run" {
			udid, err = a.pipelineUDIDFor(ep, udid, dir)
			if err != nil {
				if !dry {
					return err
				}
				udid = "booted"
			}
		}
		v, e := (ecosystem.KMPRunner{Run: a.Run, Env: a.Env}).BuildKMP(ctx, ep, info, ecosystem.KMPOptions{Scheme: scheme, Configuration: configuration, UDID: udid, Launch: sub == "run", DryRun: dry})
		return a.pipelineResult(v, e, asJSON)
	}
	manager := ecosystem.DeviceManager{Run: a.Run, Env: a.Env}
	switch sub {
	case "list":
		if dry {
			return a.pipelineResult(map[string]any{"dry_run": true, "command": []string{"ssh", ep.SSH, "xcrun devicectl list devices --json-output -"}}, nil, asJSON)
		}
		v, e := manager.ListDevices(ctx, ep)
		return a.pipelineResult(v, e, asJSON)
	case "install":
		if artifact == "" {
			return fail("INVALID_ARGUMENT", "--artifact is required", 2)
		}
		if !filepath.IsAbs(artifact) {
			artifact = filepath.Join(dir, artifact)
		}
		v, e := manager.Install(ctx, ep, device, artifact, dry)
		return a.pipelineResult(v, e, asJSON)
	default:
		v, e := manager.Launch(ctx, ep, device, bundle, dry)
		return a.pipelineResult(v, e, asJSON)
	}
}
