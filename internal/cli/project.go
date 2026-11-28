package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"blackburn/internal/config"
	"blackburn/internal/rn"
	"blackburn/internal/xcodefree"
)

func detectFramework(dir, framework string) (string, string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	switch framework {
	case "", "auto":
		if _, e := os.Stat(filepath.Join(abs, "pubspec.yaml")); e == nil {
			_, err = flutterProject(abs)
			return abs, "flutter", err
		}
		if _, e := rn.Detect(abs); e == nil {
			return abs, "react-native", nil
		} else if !errors.Is(e, rn.ErrNotReactNative) {
			return "", "", fail("INVALID_ARGUMENT", e.Error(), 2)
		}
		if _, e := nativeProject(abs); e == nil {
			return abs, "native", nil
		}
		return "", "", fail("INVALID_ARGUMENT", "cannot detect Flutter, React Native or native iOS project", 2)
	case "flutter":
		_, err = flutterProject(abs)
	case "react-native":
		_, err = rn.Detect(abs)
	case "native":
		_, err = nativeProject(abs)
	default:
		return "", "", fail("INVALID_ARGUMENT", "framework must be auto, flutter, react-native or native", 2)
	}
	if err != nil {
		return "", "", fail("INVALID_ARGUMENT", err.Error(), 2)
	}
	return abs, framework, nil
}
func nativeProject(dir string) (xcodefree.ProjectSummary, error) {
	p, err := xcodefree.DetectProject(dir)
	if err == nil && p.ProjectYML == "" && p.Workspace == "" && p.Xcodeproj == "" && p.SwiftPM == "" {
		err = fmt.Errorf("target contains no project.yml, Xcode project/workspace or .swiftpm app")
	}
	return p, err
}
func (a *App) nativeClient() xcodefree.Client {
	return xcodefree.Client{Run: xcodefree.Runner(a.Run), Env: a.Env}
}
func (a *App) project(c config.Config, args []string) error {
	if len(args) == 0 {
		return fail("INVALID_ARGUMENT", "usage: project init|info|generate|set|capability|spm|icon", 2)
	}
	op := args[0]
	switch op {
	case "target", "asset", "l10n", "storekit", "compliance":
		return a.projectExt(args)
	}
	args = args[1:]
	sub := ""
	switch op {
	case "init", "info", "generate", "set", "icon":
	case "capability", "spm":
		if len(args) == 0 {
			return fail("INVALID_ARGUMENT", "missing project operation", 2)
		}
		sub = args[0]
		args = args[1:]
	default:
		return fail("INVALID_ARGUMENT", "unknown project command "+op, 2)
	}
	dir, mode, configuration, sdk, scheme := ".", "", "Debug", "iphonesimulator", ""
	asJSON, effective, syncBack, keepAlpha := false, false, false, false
	init := xcodefree.InitOptions{Template: "swiftui", DeploymentTarget: "17.0"}
	patch := xcodefree.SettingsPatch{}
	value, url, version, product, name := "", "", "", "", ""
	f, err := pipelineParse("project "+op, args, func(f *flag.FlagSet) {
		f.StringVar(&dir, "dir", dir, "project")
		f.BoolVar(&asJSON, "json", false, "JSON output")
		if op == "info" || op == "generate" {
			f.StringVar(&mode, "mode", "", "preset")
		}
		if op == "info" {
			f.BoolVar(&effective, "effective", false, "effective settings")
			f.StringVar(&configuration, "configuration", "Debug", "configuration")
			f.StringVar(&sdk, "sdk", "iphonesimulator", "SDK")
			f.StringVar(&scheme, "scheme", "", "scheme")
		}
		if op == "generate" {
			f.BoolVar(&syncBack, "sync-back", false, "fetch generated project")
		}
		if op == "init" {
			f.StringVar(&init.Template, "template", "swiftui", "template")
			f.StringVar(&init.BundleID, "bundle-id", "", "bundle ID")
			f.StringVar(&init.TeamID, "team", "", "team")
			f.StringVar(&init.DeploymentTarget, "deployment-target", "17.0", "deployment target")
		}
		if op == "set" {
			f.StringVar(&patch.BundleID, "bundle-id", "", "bundle ID")
			f.StringVar(&patch.DisplayName, "display-name", "", "display name")
			f.StringVar(&patch.MarketingVersion, "version", "", "version")
			f.StringVar(&patch.BuildNumber, "build-number", "", "build number")
			f.StringVar(&patch.TeamID, "team", "", "team")
			f.StringVar(&patch.DeploymentTarget, "deployment-target", "", "deployment target")
			f.StringVar(&patch.SigningStyle, "signing-style", "", "signing style")
		}
		if op == "capability" {
			f.StringVar(&value, "value", "", "capability value")
		}
		if op == "spm" {
			f.StringVar(&url, "url", "", "package URL")
			f.StringVar(&version, "version", "", "version requirement")
			f.StringVar(&product, "product", "", "product")
			f.StringVar(&name, "name", "", "package name")
		}
		if op == "icon" {
			f.BoolVar(&keepAlpha, "keep-alpha", false, "preserve alpha")
		}
	})
	if err != nil {
		return err
	}
	n := 0
	if op == "init" || op == "icon" || op == "capability" && (sub == "add" || sub == "remove") || op == "spm" && (sub == "add" || sub == "remove") {
		n = 1
	}
	if f.NArg() != n {
		return fail("INVALID_ARGUMENT", "invalid project arguments", 2)
	}
	if configuration != "Debug" && configuration != "Release" || sdk != "iphonesimulator" && sdk != "iphoneos" {
		return fail("INVALID_ARGUMENT", "invalid configuration or SDK", 2)
	}
	local := func(v any, e error) error {
		if e != nil {
			return fail("INVALID_ARGUMENT", e.Error(), 2)
		}
		return a.pipelineResult(v, nil, asJSON)
	}
	switch op {
	case "init":
		init.Name = f.Arg(0)
		init.Dir = dir
		provided := false
		f.Visit(func(v *flag.Flag) {
			if v.Name == "dir" {
				provided = true
			}
		})
		if !provided {
			init.Dir = init.Name
		}
		v, e := xcodefree.InitProject(init)
		return local(v, e)
	case "set":
		v, e := xcodefree.UpdateSettings(dir, patch)
		return local(v, e)
	case "icon":
		v, e := xcodefree.InstallAppIcon(dir, f.Arg(0), !keepAlpha)
		return local(v, e)
	case "capability":
		switch sub {
		case "catalog":
			return local(xcodefree.Catalog(), nil)
		case "list":
			v, e := xcodefree.ListCapabilities(dir)
			return local(v, e)
		case "add":
			e := xcodefree.AddCapability(dir, f.Arg(0), value)
			return local(map[string]any{"capability": f.Arg(0), "added": e == nil}, e)
		case "remove":
			e := xcodefree.RemoveCapability(dir, f.Arg(0), value)
			return local(map[string]any{"capability": f.Arg(0), "removed": e == nil}, e)
		}
		return fail("INVALID_ARGUMENT", "unknown capability command", 2)
	case "spm":
		switch sub {
		case "list":
			v, e := xcodefree.ListSPMPackages(dir)
			return local(v, e)
		case "add":
			if name != "" {
				url = f.Arg(0)
			} else {
				name = f.Arg(0)
			}
			e := xcodefree.AddSPMPackage(dir, xcodefree.SPMPackage{Name: name, URL: url, Requirement: version, Product: product})
			return local(map[string]any{"package": name, "added": e == nil}, e)
		case "remove":
			e := xcodefree.RemoveSPMPackage(dir, f.Arg(0))
			return local(map[string]any{"package": f.Arg(0), "removed": e == nil}, e)
		}
		return fail("INVALID_ARGUMENT", "unknown spm command", 2)
	case "info":
		if !effective {
			v, e := xcodefree.DetectProject(dir)
			return local(v, e)
		}
	}
	_, _, ep, err := a.pipelineEndpoint(c, mode)
	if err != nil {
		return err
	}
	timeout := a.Timeout
	if op == "generate" {
		timeout = a.longTimeout()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	client := a.nativeClient()
	if op == "generate" {
		v, e := client.GenerateXcodeproj(ctx, dir, ep, syncBack)
		return a.pipelineResult(v, e, asJSON)
	}
	v, e := client.EffectiveBuildSettings(ctx, dir, ep, scheme, configuration, sdk)
	return a.pipelineResult(v, e, asJSON)
}

func (a *App) projectPipeline(c config.Config, op string, args []string) error {
	dir, framework, mode, target, configuration, scheme, udid, bundle := ".", "auto", "", "simulator", "Debug", "", "", ""
	dry, asJSON := false, false
	lines := 0
	f, err := pipelineParse(op, args, func(f *flag.FlagSet) {
		f.StringVar(&dir, "dir", dir, "project")
		f.StringVar(&mode, "mode", "", "preset")
		f.StringVar(&udid, "udid", "", "simulator")
		if op != "logs" {
			f.StringVar(&scheme, "scheme", "", "scheme")
			f.BoolVar(&dry, "dry-run", false, "plan only")
			f.BoolVar(&asJSON, "json", false, "JSON output")
		}
		if op == "build" {
			f.StringVar(&framework, "framework", "auto", "framework")
			f.StringVar(&target, "target", "simulator", "target")
			f.StringVar(&configuration, "configuration", "Debug", "configuration")
		}
		if op == "logs" {
			f.StringVar(&bundle, "bundle-id", "", "bundle ID")
			f.IntVar(&lines, "lines", 0, "number of lines")
		}
	})
	if err != nil {
		return err
	}
	if f.NArg() != 0 || lines < 0 {
		return fail("INVALID_ARGUMENT", "invalid pipeline arguments", 2)
	}
	if target != "simulator" && target != "device" || configuration != "Debug" && configuration != "Release" {
		return fail("INVALID_ARGUMENT", "invalid target or configuration", 2)
	}
	_, _, ep, err := a.pipelineEndpoint(c, mode)
	if err != nil {
		return err
	}
	timeout := a.Timeout
	if op == "build" || op == "test" {
		timeout = a.longTimeout()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if op == "logs" {
		udid, err = a.pipelineUDIDFor(ep, udid, dir)
		if err != nil {
			return err
		}
		if bundle == "" {
			if p, e := xcodefree.DetectProject(dir); e == nil {
				bundle = p.BundleID
			}
		}
		argv := xcodefree.StreamLogsCommand(ep, udid, bundle, lines)
		if len(argv) == 0 {
			return fail("INVALID_ARGUMENT", "invalid log endpoint", 2)
		}
		fmt.Fprintln(a.Out, argv)
		out, e := a.Run(ctx, argv, a.Env)
		fmt.Fprint(a.Out, out)
		return e
	}
	if op == "test" {
		udid, err = a.pipelineUDIDFor(ep, udid, dir)
		if err != nil {
			return err
		}
		v, e := a.nativeClient().Test(ctx, dir, ep, xcodefree.TestOptions{Scheme: scheme, UDID: udid, DryRun: dry})
		return a.pipelineResult(v, e, asJSON)
	}
	if target == "simulator" && udid == "" {
		s, e := a.session()
		if e != nil {
			return e
		}
		if s.Stage != "STOPPED" && s.Endpoint.SSH == ep.SSH {
			udid = s.DeviceFor(dir)
		}
	}
	dir, framework, err = detectFramework(dir, framework)
	if err != nil {
		return err
	}
	switch framework {
	case "flutter":
		return a.flutterBuild(dir, target, configuration, udid, ep, dry, asJSON)
	case "react-native":
		info, e := rn.Detect(dir)
		if e != nil {
			return pipelineError(e)
		}
		v, e := a.rnPipeline().Build(ctx, info, ep.SSH, rn.BuildOptions{Configuration: configuration, Target: target, Scheme: scheme, UDID: udid, MetroPort: 8101, DryRun: dry})
		return a.pipelineResult(v, e, asJSON)
	default:
		v, e := a.nativeClient().Build(ctx, dir, ep, xcodefree.BuildOptions{Configuration: configuration, Target: target, Scheme: scheme, UDID: udid, DryRun: dry})
		return a.pipelineResult(v, e, asJSON)
	}
}
