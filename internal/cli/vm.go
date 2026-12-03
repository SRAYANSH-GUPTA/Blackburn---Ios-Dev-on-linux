package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"blackburn/internal/config"
	"blackburn/internal/vm"
)

func (a *App) vmCommand(c config.Config, args []string) error {
	if len(args) == 0 {
		return fail("INVALID_ARGUMENT", "usage: vm build|create|migrate|gpus|next|ssh-bootstrap|qmp", 2)
	}
	sub, args := args[0], args[1:]
	paths := a.vmPaths(c)
	switch sub {
	case "-h", "--help", "help":
		fmt.Fprintln(a.Out, "Usage: blackburn vm <build|create|migrate|gpus|next|ssh-bootstrap|qmp> [arguments]")
		return nil
	case "build":
		upstream, containerImage := false, false
		f, err := parse("vm build", args, func(f *flag.FlagSet) {
			f.BoolVar(&upstream, "upstream", false, "build unpatched upstream runtime")
			f.BoolVar(&containerImage, "container-image", false, "build the runtime container image")
		})
		if err != nil {
			return err
		}
		if f.NArg() != 0 {
			return fail("INVALID_ARGUMENT", "unexpected vm build arguments", 2)
		}
		unlock, err := a.lockOp("vm build")
		if err != nil {
			return err
		}
		defer unlock()
		ctx, cancel := context.WithTimeout(context.Background(), a.longTimeout())
		defer cancel()
		runner := func(ctx context.Context, dir string, argv, env []string) (string, error) {
			return a.Run(ctx, append([]string{"env", "-C", dir}, argv...), env)
		}
		return vm.Build(ctx, paths, vm.BuildOptions{Upstream: upstream, ContainerImage: containerImage || paths.Runtime == "container", RepoRoot: a.Root, Runner: runner})
	case "create":
		name, disk := paths.VMName, ""
		start := false
		f, err := parse("vm create", args, func(f *flag.FlagSet) {
			f.StringVar(&name, "name", name, "VM name")
			f.StringVar(&disk, "disk", "", "disk size")
			f.BoolVar(&start, "start", false, "start after creation")
		})
		if err != nil {
			return err
		}
		if f.NArg() != 0 {
			return fail("INVALID_ARGUMENT", "unexpected vm create arguments", 2)
		}
		effective, mode, err := config.Effective(c, "", a.Env)
		if err != nil {
			return fail("INVALID_CONFIG", err.Error(), 2)
		}
		profile := effective.Profiles[mode]
		if !effective.Endpoints[profile.Endpoint].IsLocalVM() {
			return fail("CAPABILITY_UNSUPPORTED", "vm create requires an active local VM profile", 3)
		}
		if !validVMName(name) {
			return fail("INVALID_ARGUMENT", "invalid VM name", 2)
		}
		unlock, err := a.lockOp("vm create")
		if err != nil {
			return err
		}
		defer unlock()
		paths.VMName = name
		paths.VMDir = filepath.Join(paths.ReimsDataDir, "vms", name)
		paths.VMRunDir = filepath.Join(paths.RunDir, name)
		ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
		defer cancel()
		return vm.Create(ctx, paths, vm.CreateOptions{Profile: profile, Config: effective, DiskSize: disk, Start: start}, vm.Runner(a.Run))
	case "migrate":
		opts := vm.MigrateOptions{Home: paths.Home, ConfigPath: a.ConfigPath, Env: a.Env, Run: vm.Runner(a.Run)}
		f, err := parse("vm migrate", args, func(f *flag.FlagSet) {
			f.StringVar(&opts.Source, "source", "", "legacy data directory")
			f.StringVar(&opts.Destination, "destination", paths.DataDir, "Blackburn data directory")
			f.BoolVar(&opts.DryRun, "dry-run", false, "inspect and print actions without writes")
			f.BoolVar(&opts.Copy, "copy", false, "copy rather than move VM data")
			f.BoolVar(&opts.Force, "force", false, "retain a non-empty destination as backup")
		})
		if err != nil {
			return err
		}
		if f.NArg() != 0 {
			return fail("INVALID_ARGUMENT", "unexpected vm migrate arguments", 2)
		}
		if !opts.DryRun {
			unlock, err := a.lockOp("vm migrate")
			if err != nil {
				return err
			}
			defer unlock()
		}
		ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
		defer cancel()
		result, err := vm.Migrate(ctx, opts)
		if err != nil {
			return err
		}
		a.json(result)
		return nil
	case "gpus":
		if len(args) != 0 {
			return fail("INVALID_ARGUMENT", "usage: vm gpus", 2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
		defer cancel()
		gpus, err := vm.GPUs(ctx, paths, vm.Runner(a.Run))
		if err != nil {
			return err
		}
		for _, gpu := range gpus {
			fmt.Fprintln(a.Out, gpu)
		}
		return nil
	case "next":
		if len(args) != 0 {
			return fail("INVALID_ARGUMENT", "usage: vm next", 2)
		}
		entries, err := os.ReadDir(filepath.Join(paths.ReimsDataDir, "vms"))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		existing := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.IsDir() {
				existing = append(existing, entry.Name())
			}
		}
		name := vm.Next(existing)
		fmt.Fprintf(a.Out, "Next VM name: %s\nCreate it with: blackburn vm create --name=%s\n", name, name)
		return nil
	case "ssh-bootstrap":
		if len(args) != 0 {
			return fail("INVALID_ARGUMENT", "usage: vm ssh-bootstrap", 2)
		}
		unlock, err := a.lockOp("vm ssh-bootstrap")
		if err != nil {
			return err
		}
		defer unlock()
		return vm.SSHBootstrap(paths.Home, vm.Runner(a.Run))
	case "qmp":
		return a.vmQMP(paths, args)
	default:
		return fail("INVALID_ARGUMENT", "unknown vm command "+sub, 2)
	}
}

func (a *App) vmQMP(paths vm.Paths, args []string) error {
	if len(args) == 0 {
		return fail("INVALID_ARGUMENT", "usage: vm qmp <status|powerdown|screendump|send-key>", 2)
	}
	op := args[0]
	args = args[1:]
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	qmp, err := vm.Connect(ctx, filepath.Join(paths.RunDir, paths.VMName+".qmp"))
	if err != nil {
		return err
	}
	defer qmp.Close()
	switch op {
	case "status":
		if len(args) != 0 {
			break
		}
		status, err := qmp.QueryStatusContext(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(a.Out).Encode(status)
	case "powerdown":
		if len(args) != 0 {
			break
		}
		return qmp.SystemPowerdownContext(ctx)
	case "screendump":
		if len(args) != 1 || args[0] == "" || strings.HasPrefix(args[0], "-") {
			break
		}
		return qmp.ScreendumpContext(ctx, args[0])
	case "send-key":
		hold := 100
		f, err := parse("vm qmp send-key", args, func(f *flag.FlagSet) { f.IntVar(&hold, "hold-ms", hold, "key hold time in milliseconds") })
		if err != nil {
			return err
		}
		if f.NArg() == 0 || hold < 0 || hold > 60000 {
			break
		}
		return qmp.SendKeyContext(ctx, f.Args(), hold)
	default:
		return fail("INVALID_ARGUMENT", "unknown vm qmp command "+op, 2)
	}
	return fail("INVALID_ARGUMENT", "invalid arguments for vm qmp "+op, 2)
}
