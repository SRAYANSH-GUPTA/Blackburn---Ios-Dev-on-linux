package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"blackburn/internal/asc"
	"blackburn/internal/config"
	"blackburn/internal/rn"
	"blackburn/internal/toolchain"
)

// pipelineParse permits the documented positional arguments before flags.
func pipelineParse(name string, args []string, setup func(*flag.FlagSet)) (*flag.FlagSet, error) {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	setup(f)
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positional = append(positional, arg)
			continue
		}
		flags = append(flags, arg)
		key, _, has := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if v := f.Lookup(key); v != nil && !has {
			b, ok := v.Value.(interface{ IsBoolFlag() bool })
			if !ok || !b.IsBoolFlag() {
				if i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
			}
		}
	}
	if err := f.Parse(append(append(flags, "--"), positional...)); err != nil {
		return nil, fail("INVALID_ARGUMENT", err.Error(), 2)
	}
	return f, nil
}

func (a *App) pipelineEndpoint(c config.Config, mode string) (string, config.Profile, config.Endpoint, error) {
	if mode == "" {
		s, err := a.session()
		if err != nil {
			return "", config.Profile{}, config.Endpoint{}, err
		}
		if s.Mode != "" && s.Stage != "STOPPED" && s.Endpoint.SSH != "" && s.Endpoint.Provider != "direct-ios" {
			return s.Mode, s.Profile, s.Endpoint, nil
		}
	}
	ec, m, err := config.Effective(c, mode, a.Env)
	if err != nil {
		return "", config.Profile{}, config.Endpoint{}, fail("INVALID_CONFIG", err.Error(), 2)
	}
	p := ec.Profiles[m]
	ep := ec.Endpoints[p.Endpoint]
	if ep.Provider == "direct-ios" {
		return m, p, ep, fail("CAPABILITY_UNSUPPORTED", "operation requires a macOS endpoint", 3)
	}
	return m, p, ep, nil
}
func pipelineError(err error) error {
	switch {
	case errors.Is(err, toolchain.ErrIncompatibleArch):
		return fail("INCOMPATIBLE_ARCH", err.Error(), 3)
	case errors.Is(err, rn.ErrNotReactNative):
		return fail("INVALID_ARGUMENT", err.Error(), 2)
	case errors.Is(err, asc.ErrIncompatiblePlatform):
		return fail("INCOMPATIBLE_PLATFORM", err.Error(), 3)
	}
	return err
}
func (a *App) pipelineResult(v any, err error, asJSON bool) error {
	if err != nil {
		return pipelineError(err)
	}
	if asJSON {
		a.json(v)
	} else {
		fmt.Fprintf(a.Out, "%+v\n", v)
	}
	return nil
}
func (a *App) toolchain(c config.Config, args []string) error {
	if len(args) == 0 {
		return fail("INVALID_ARGUMENT", "usage: toolchain status|sync|select|repair", 2)
	}
	op := args[0]
	mode := ""
	asJSON, dry := false, false
	o := toolchain.SyncOptions{}
	switch op {
	case "status", "sync", "select", "repair":
	default:
		return fail("INVALID_ARGUMENT", "unknown toolchain command "+op, 2)
	}
	f, err := pipelineParse("toolchain "+op, args[1:], func(f *flag.FlagSet) {
		f.StringVar(&mode, "mode", "", "preset")
		f.BoolVar(&asJSON, "json", false, "JSON output")
		if op == "sync" {
			f.BoolVar(&o.Tools, "tools", false, "tools")
			f.BoolVar(&o.AppleTools, "apple-tools", false, "Apple tools")
			f.BoolVar(&o.Pool, "pool", false, "pool")
			f.StringVar(&o.XcodeXIP, "xcode", "", "Xcode XIP")
			f.StringVar(&o.RuntimeDMG, "runtime", "", "runtime DMG")
			f.BoolVar(&o.DownloadRuntime, "download-runtime", false, "download runtime")
		}
		if op == "sync" || op == "repair" {
			f.BoolVar(&dry, "dry-run", false, "plan only")
		}
	})
	if err != nil {
		return err
	}
	n := 0
	if op == "select" {
		n = 1
	}
	if f.NArg() != n {
		return fail("INVALID_ARGUMENT", "invalid toolchain arguments", 2)
	}
	_, _, ep, err := a.pipelineEndpoint(c, mode)
	if err != nil {
		return err
	}
	timeout := a.Timeout
	if op == "sync" {
		timeout = a.longTimeout()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	manager := toolchain.Manager{Run: toolchain.Runner(a.Run), Root: a.Root, Env: a.Env, Home: a.env("HOME", "")}
	switch op {
	case "status":
		v, e := manager.Status(ctx, ep)
		return a.pipelineResult(v, e, asJSON)
	case "select":
		v, e := manager.SelectXcode(ctx, ep, f.Arg(0))
		return a.pipelineResult(v, e, asJSON)
	case "sync":
		o.DryRun = dry
		v, e := manager.Sync(ctx, ep, o)
		return a.pipelineResult(v, e, asJSON)
	default:
		v, e := manager.Repair(ctx, ep, dry)
		return a.pipelineResult(v, e, asJSON)
	}
}
