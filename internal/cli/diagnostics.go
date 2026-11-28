package cli

import (
	"blackburn/internal/config"
	"blackburn/internal/diagnostics"
	"context"
	"flag"
	"path/filepath"
	"strings"
)

func (a *App) diagnostics(c config.Config, op string, args []string) error {
	sub := ""
	if op == "crash" {
		if len(args) == 0 || args[0] != "list" && args[0] != "symbolicate" {
			return fail("INVALID_ARGUMENT", "usage: crash list|symbolicate", 2)
		}
		sub = args[0]
		args = args[1:]
	}
	dir, app, ips, dsym := ".", "", "", ""
	dry, asJSON := false, false
	opts := diagnostics.ProfileOptions{Template: "time-profiler", DurationSec: 10}
	f, err := pipelineParse(op, args, func(f *flag.FlagSet) {
		f.StringVar(&dir, "dir", dir, "project")
		f.BoolVar(&dry, "dry-run", false, "plan only")
		f.BoolVar(&asJSON, "json", false, "JSON output")
		if op == "crash" {
			f.StringVar(&app, "app", "", "app filter")
			f.StringVar(&ips, "ips", "", "IPS file")
			f.StringVar(&dsym, "dsym", "", "guest dSYM")
		} else {
			f.StringVar(&opts.UDID, "udid", "", "simulator")
			f.StringVar(&opts.BundleID, "bundle-id", "", "bundle ID")
			f.StringVar(&opts.Template, "template", opts.Template, "profile template")
			f.IntVar(&opts.DurationSec, "duration", 10, "seconds")
			f.StringVar(&opts.OutputPath, "out", "", "trace output")
		}
	})
	if err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fail("INVALID_ARGUMENT", "unexpected diagnostics arguments", 2)
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if ips != "" && !filepath.IsAbs(ips) && !strings.HasPrefix(ips, "remote:") && !strings.HasPrefix(ips, "~/Library/") {
		ips = filepath.Join(dir, ips)
	}
	if opts.OutputPath != "" && !filepath.IsAbs(opts.OutputPath) {
		opts.OutputPath = filepath.Join(dir, opts.OutputPath)
	}
	_, _, ep, err := a.pipelineEndpoint(c, "")
	if err != nil {
		return err
	}
	client := diagnostics.Client{Run: diagnostics.Runner(a.Run), Env: a.Env}
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
	defer cancel()
	if op == "profile" {
		opts.DryRun = dry
		opts.UDID, err = a.pipelineUDIDFor(ep, opts.UDID, dir)
		if err != nil {
			if !dry {
				return err
			}
			opts.UDID = "booted"
		}
		v, e := client.RecordProfile(ctx, ep, opts)
		return a.pipelineResult(v, e, asJSON)
	}
	if sub == "symbolicate" {
		if ips == "" {
			return fail("INVALID_ARGUMENT", "--ips is required", 2)
		}
		v, e := client.Symbolicate(ctx, ep, ips, dsym, dry)
		return a.pipelineResult(v, e, asJSON)
	}
	if dry {
		return a.pipelineResult(map[string]any{"dry_run": true, "app": app, "command": []string{"ssh", ep.SSH, "find ~/Library/Logs/DiagnosticReports -name '*.ips'"}}, nil, asJSON)
	}
	v, e := client.ListCrashes(ctx, ep, app)
	return a.pipelineResult(v, e, asJSON)
}
