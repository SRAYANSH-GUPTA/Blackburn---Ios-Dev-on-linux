package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"blackburn/internal/asc"
	"blackburn/internal/config"
	"blackburn/internal/rn"
	"blackburn/internal/xcodefree"
)

func (a *App) ascPath() string {
	return a.env("BLACKBURN_ASC_CONFIG", filepath.Join(filepath.Dir(a.ConfigPath), "asc.toml"))
}
func (a *App) signing(c config.Config, args []string) error {
	if len(args) == 0 {
		return fail("INVALID_ARGUMENT", "usage: signing status|init-keychain|import-p12|sync", 2)
	}
	op := args[0]
	switch op {
	case "status", "init-keychain", "import-p12", "sync":
	default:
		return fail("INVALID_ARGUMENT", "unknown signing command", 2)
	}
	mode, keychain, method, bundle := "", "blackburn-build.keychain-db", "auto", ""
	asJSON, dry, readonly := false, false, false
	f, err := pipelineParse("signing "+op, args[1:], func(f *flag.FlagSet) {
		f.StringVar(&mode, "mode", "", "preset")
		f.StringVar(&keychain, "keychain", keychain, "keychain")
		f.BoolVar(&asJSON, "json", false, "JSON output")
		if op != "status" {
			f.BoolVar(&dry, "dry-run", false, "plan only")
		}
		if op == "sync" {
			f.StringVar(&method, "method", "auto", "auto|match|sigh")
			f.StringVar(&bundle, "bundle-id", "", "bundle ID")
			f.BoolVar(&readonly, "readonly", false, "readonly provisioning")
		}
	})
	if err != nil {
		return err
	}
	n := 0
	if op == "import-p12" {
		n = 1
	}
	if f.NArg() != n {
		return fail("INVALID_ARGUMENT", "invalid signing arguments", 2)
	}
	if method != "auto" && method != "match" && method != "sigh" {
		return fail("INVALID_ARGUMENT", "method must be auto, match or sigh", 2)
	}
	pass, p12 := a.env("BLACKBURN_KEYCHAIN_PASSWORD", ""), a.env("BLACKBURN_P12_PASSWORD", "")
	if !dry && (op == "init-keychain" || op == "import-p12") && pass == "" {
		return fail("INVALID_ARGUMENT", "BLACKBURN_KEYCHAIN_PASSWORD is required", 2)
	}
	if !dry && op == "import-p12" && p12 == "" {
		return fail("INVALID_ARGUMENT", "BLACKBURN_P12_PASSWORD is required", 2)
	}
	_, _, ep, err := a.pipelineEndpoint(c, mode)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
	defer cancel()
	manager := asc.KeychainManager{Run: asc.Runner(a.Run), Env: a.Env}
	switch op {
	case "status":
		v, e := manager.SigningStatus(ctx, ep, keychain)
		return a.pipelineResult(v, e, asJSON)
	case "init-keychain":
		v, e := manager.InitKeychain(ctx, ep, keychain, pass, dry)
		return a.pipelineResult(v, e, asJSON)
	case "import-p12":
		v, e := manager.ImportP12(ctx, ep, f.Arg(0), keychain, pass, p12, dry)
		return a.pipelineResult(v, e, asJSON)
	default:
		creds, e := asc.LoadCreds(a.ascPath(), a.Env)
		if e != nil {
			return e
		}
		v, e := manager.SyncProvisioning(ctx, ep, asc.SyncProvisioningOpts{Method: method, Credentials: creds, BundleID: bundle, KeychainName: keychain, KeychainPass: pass, ReadOnly: readonly, DryRun: dry})
		return a.pipelineResult(v, e, asJSON)
	}
}

func (a *App) deploy(c config.Config, args []string) error {
	if len(args) == 0 {
		return fail("INVALID_ARGUMENT", "usage: deploy auth|archive|validate|upload|release", 2)
	}
	op := args[0]
	switch op {
	case "metadata", "screenshots", "groups", "submit":
		return a.deployRelease(args)
	}
	args = args[1:]
	authOp := ""
	switch op {
	case "archive", "validate", "upload", "release":
	case "auth":
		if len(args) == 0 {
			return fail("INVALID_ARGUMENT", "usage: deploy auth set|status|verify", 2)
		}
		authOp = args[0]
		args = args[1:]
		if authOp != "set" && authOp != "status" && authOp != "verify" {
			return fail("INVALID_ARGUMENT", "unknown auth command", 2)
		}
	default:
		return fail("INVALID_ARGUMENT", "unknown deploy command", 2)
	}
	dir, framework, scheme, configuration, method, output, mode := ".", "auto", "", "Release", "app-store-connect", ".", ""
	appID, buildNumber, track, notes := "", "", "testflight", ""
	asJSON, dry, offline, wait, bump := false, false, false, false, false
	auth := asc.Credentials{}
	f, err := pipelineParse("deploy "+op, args, func(f *flag.FlagSet) {
		f.BoolVar(&asJSON, "json", false, "JSON output")
		if op == "auth" {
			if authOp == "set" {
				f.StringVar(&auth.KeyID, "key-id", "", "key ID")
				f.StringVar(&auth.IssuerID, "issuer-id", "", "issuer ID")
				f.StringVar(&auth.KeyPath, "key-path", "", "p8 file")
				f.StringVar(&auth.TeamID, "team-id", "", "team ID")
			}
			return
		}
		f.StringVar(&mode, "mode", "", "preset")
		f.BoolVar(&dry, "dry-run", false, "plan only")
		if op == "archive" || op == "release" {
			f.StringVar(&dir, "dir", dir, "project")
			f.StringVar(&framework, "framework", "auto", "framework")
			f.StringVar(&output, "output", ".", "output directory")
		}
		if op == "archive" {
			f.StringVar(&scheme, "scheme", "", "scheme")
			f.StringVar(&configuration, "configuration", "Release", "configuration")
			f.StringVar(&method, "method", "app-store-connect", "export method")
		}
		if op == "validate" {
			f.BoolVar(&offline, "offline", false, "offline validation")
		}
		if op == "upload" {
			f.StringVar(&appID, "app-id", "", "ASC app ID")
			f.StringVar(&buildNumber, "build-number", "", "build number")
		}
		if op == "upload" || op == "release" {
			f.StringVar(&track, "track", "testflight", "track")
			f.BoolVar(&wait, "wait", false, "wait for processing")
			f.StringVar(&notes, "release-notes", "", "release notes")
		}
		if op == "release" {
			f.BoolVar(&bump, "bump-build", false, "increment build number")
		}
	})
	if err != nil {
		return err
	}
	n := 0
	if op == "validate" || op == "upload" {
		n = 1
	}
	if f.NArg() != n {
		return fail("INVALID_ARGUMENT", "invalid deploy arguments", 2)
	}
	if track != "testflight" && track != "appstore" {
		return fail("INVALID_ARGUMENT", "track must be testflight or appstore", 2)
	}
	if configuration != "Debug" && configuration != "Release" {
		return fail("INVALID_ARGUMENT", "configuration must be Debug or Release", 2)
	}
	if method != "app-store-connect" && method != "release-testing" && method != "debugging" {
		return fail("INVALID_ARGUMENT", "invalid export method", 2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.longTimeout())
	defer cancel()
	if op == "auth" && authOp == "set" {
		if auth.KeyPath != "" {
			auth.KeyPath, err = filepath.Abs(auth.KeyPath)
			if err != nil {
				return err
			}
		}
		if err = asc.SaveCreds(a.ascPath(), auth); err != nil {
			return fail("INVALID_ARGUMENT", err.Error(), 2)
		}
		return a.pipelineResult(auth, nil, asJSON)
	}
	creds, err := asc.LoadCreds(a.ascPath(), a.Env)
	if err != nil {
		return err
	}
	client := &asc.Client{Creds: creds}
	if op == "auth" {
		if authOp == "status" {
			return a.pipelineResult(map[string]any{"schema_version": 1, "configured": creds.KeyID != "" && creds.IssuerID != "" && creds.KeyPath != "", "credentials": creds}, nil, asJSON)
		}
		v, e := client.VerifyAuth(ctx)
		return a.pipelineResult(v, e, asJSON)
	}
	if op == "validate" && offline {
		report, e := asc.ValidateIPA(f.Arg(0))
		return a.pipelineResult(asc.ValidationResult{IPA: report, Offline: true}, e, asJSON)
	}
	_, _, ep, err := a.pipelineEndpoint(c, mode)
	if err != nil {
		return err
	}
	deployer := asc.Deployer{Run: asc.Runner(a.Run), Env: a.Env}
	if op == "validate" {
		v, e := deployer.ValidateRemote(ctx, ep, creds, f.Arg(0), offline, dry)
		return a.pipelineResult(v, e, asJSON)
	}
	if op == "upload" {
		v, e := deployer.Upload(ctx, ep, creds, client, asc.UploadRequest{IPAPath: f.Arg(0), AppID: appID, BuildNumber: buildNumber, Track: track, Wait: wait || notes != "", ReleaseNotes: notes, DryRun: dry})
		return a.pipelineResult(v, e, asJSON)
	}
	dir, framework, err = detectFramework(dir, framework)
	if err != nil {
		return err
	}

	req, preparation, err := a.prepareArchive(ctx, dir, framework, scheme, ep)
	if err != nil {
		return err
	}
	req.Configuration = configuration
	req.OutputDir = output
	req.Export = asc.ExportSpec{Method: method, TeamID: creds.TeamID}
	req.DryRun = dry
	// Validate the complete archive request before running any preparation command.
	planned, err := deployer.ArchiveAndExport(ctx, ep, creds, func() asc.ArchiveRequest { r := req; r.DryRun = true; return r }())
	if err != nil {
		return pipelineError(err)
	}
	if !dry {
		if bump {
			if err = bumpProjectBuild(dir, framework); err != nil {
				return err
			}
		}
		for _, argv := range preparation {
			if _, err = a.Run(ctx, argv, a.Env); err != nil {
				return err
			}
		}
		if framework == "react-native" {
			if err = a.discoverRNArchive(ep, &req, scheme); err != nil {
				return err
			}
		}
		// ArchiveAndExport quotes ProjectDir literally, so resolve HOME rather than passing a tilde.
		home, e := a.ssh(ep, `printf '%s' "$HOME"`)
		if e != nil {
			return e
		}
		home = strings.TrimSpace(home)
		if !filepath.IsAbs(home) || strings.ContainsAny(home, "\r\n\x00") {
			return fail("OPERATION_FAILED", "guest returned invalid HOME", 5)
		}
		req.ProjectDir = filepath.ToSlash(filepath.Join(home, strings.TrimPrefix(req.ProjectDir, "~/")))
		planned, err = deployer.ArchiveAndExport(ctx, ep, creds, req)
		if err != nil {
			return pipelineError(err)
		}
	}
	prepText := []string{}
	if bump {
		prepText = append(prepText, "increment project build number")
	}
	for _, argv := range preparation {
		prepText = append(prepText, strings.Join(argv, " "))
	}
	planned.Plan = append(prepText, planned.Plan...)
	if op == "archive" {
		return a.pipelineResult(planned, nil, asJSON)
	}
	if dry {
		return a.pipelineResult(map[string]any{"schema_version": 1, "dry_run": true, "archive": planned, "track": track, "steps": []string{"validate exported device IPA", "upload to App Store Connect", "wait for processing when requested", "apply release notes when provided"}}, nil, asJSON)
	}
	if wait || notes != "" {
		bundle, number, e := a.releaseMetadata(ep, req)
		if e != nil {
			return e
		}
		buildNumber = number
		apps, e := client.VerifyAuth(ctx)
		if e != nil {
			return e
		}
		for _, app := range apps {
			if app.BundleID == bundle {
				appID = app.ID
				break
			}
		}
		if appID == "" {
			return fail("UNMET_PREREQUISITE", "could not resolve ASC app ID from project bundle identifier", 3)
		}
	}

	v, e := deployer.Upload(ctx, ep, creds, client, asc.UploadRequest{IPAPath: planned.IPAPath, AppID: appID, BuildNumber: buildNumber, Track: track, Wait: wait || notes != "", ReleaseNotes: notes})
	return a.pipelineResult(v, e, asJSON)
}

func (a *App) prepareArchive(ctx context.Context, dir, framework, scheme string, ep config.Endpoint) (asc.ArchiveRequest, [][]string, error) {
	req := asc.ArchiveRequest{Framework: framework, Scheme: scheme}
	var commands [][]string
	sum := sha256.Sum256([]byte(dir))
	remote := fmt.Sprintf(".blackburn/workspaces/%x", sum[:8])
	req.ProjectDir = "~/" + remote
	ssh := func(command string) []string { return []string{"ssh", "-o", "BatchMode=yes", ep.SSH, command} }
	if framework == "react-native" {
		info, err := rn.Detect(dir)
		if err != nil {
			return req, nil, err
		}
		plan, err := a.rnPipeline().Prebuild(ctx, info, ep.SSH, rn.PrebuildOptions{Pods: true, DryRun: true})
		if err != nil {
			return req, nil, err
		}
		commands = plan.Commands
		req.ProjectDir = plan.RemoteDir
		if info.Lockfile != "" {
			rel, e := filepath.Rel(filepath.Dir(info.Lockfile), info.Dir)
			if e != nil {
				return req, nil, e
			}
			if rel != "." {
				req.ProjectDir += "/" + filepath.ToSlash(rel)
			}
		}
		if req.Scheme == "" {
			req.Scheme = info.Scheme
		}
		req.AppName = req.Scheme
		if info.Workspace != "" {
			req.Workspace = "ios/" + filepath.Base(info.Workspace)
		} else if info.Project != "" {
			req.Project = "ios/" + filepath.Base(info.Project)
		} else {
			req.Workspace = "ios/" + req.Scheme + ".xcworkspace"
		}

		return req, commands, nil
	}
	commands = [][]string{ssh("mkdir -p \"$HOME\"/" + quote(remote)), {"rsync", "-az", "--exclude=.git", "--exclude=DerivedData", "--exclude=build", "--exclude=.dart_tool", "--", dir + "/", ep.SSH + ":" + remote + "/"}}
	if framework == "flutter" {
		if req.Scheme == "" {
			req.Scheme = "Runner"
		}
		req.Workspace = "ios/Runner.xcworkspace"
		return req, commands, nil
	}
	p, err := xcodefree.DetectProject(dir)
	if err != nil {
		return req, nil, err
	}
	if req.Scheme == "" {
		req.Scheme = p.Name
	}
	req.AppName = p.Name
	if p.Workspace != "" {
		rel, e := filepath.Rel(dir, p.Workspace)
		if e != nil {
			return req, nil, e
		}
		req.Workspace = filepath.ToSlash(rel)
	} else if p.Xcodeproj != "" {
		rel, e := filepath.Rel(dir, p.Xcodeproj)
		if e != nil {
			return req, nil, e
		}
		req.Project = filepath.ToSlash(rel)
	} else {
		req.Project = p.Name + ".xcodeproj"
	}
	if p.ProjectYML != "" {
		rel, e := filepath.Rel(dir, filepath.Dir(p.ProjectYML))
		if e != nil {
			return req, nil, e
		}
		if p.Workspace == "" && p.Xcodeproj == "" {
			req.Project = filepath.ToSlash(filepath.Join(rel, p.Name+".xcodeproj"))
		}
		commands = append(commands, ssh("cd \"$HOME\"/"+quote(remote+"/"+filepath.ToSlash(rel))+" && xcodegen generate"))
	}
	return req, commands, nil
}

func bumpProjectBuild(dir, framework string) error {
	if framework == "flutter" {
		path := filepath.Join(dir, "pubspec.yaml")
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.Split(string(b), "\n")
		for i, line := range lines {
			if strings.HasPrefix(line, "version:") {
				version := strings.TrimSpace(strings.TrimPrefix(line, "version:"))
				v, n, ok := strings.Cut(version, "+")
				number := 0
				if ok {
					number, err = strconv.Atoi(n)
					if err != nil {
						return fail("INVALID_ARGUMENT", "Flutter build number must be numeric", 2)
					}
				}
				lines[i] = "version: " + v + "+" + strconv.Itoa(number+1)
				return config.Atomic(path, []byte(strings.Join(lines, "\n")))
			}
		}
		return fail("INVALID_ARGUMENT", "pubspec.yaml has no version", 2)
	}
	root := dir
	if framework == "react-native" {
		info, e := rn.Detect(dir)
		if e != nil {
			return e
		}
		// shortcut: Expo build bumps use app.json; support dynamic configs when a project requires them.
		if info.ExpoVersion != "" {
			path := filepath.Join(dir, "app.json")
			b, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			var doc map[string]any
			if e = json.Unmarshal(b, &doc); e != nil {
				return e
			}
			expo, ok := doc["expo"].(map[string]any)
			if !ok {
				return fail("INVALID_ARGUMENT", "Expo build bump requires app.json expo configuration", 2)
			}
			ios, ok := expo["ios"].(map[string]any)
			if !ok {
				ios = map[string]any{}
				expo["ios"] = ios
			}
			number := 0
			if old, ok := ios["buildNumber"]; ok {
				number, e = strconv.Atoi(fmt.Sprint(old))
				if e != nil {
					return fail("INVALID_ARGUMENT", "Expo build number must be numeric", 2)
				}
			}
			ios["buildNumber"] = strconv.Itoa(number + 1)
			b, e = json.MarshalIndent(doc, "", "  ")
			if e != nil {
				return e
			}
			return config.Atomic(path, append(b, '\n'))
		}
		root = filepath.Join(dir, "ios")
		if info.Project != "" {
			return bumpPBXProject(info.Project)
		}
	}
	p, err := xcodefree.DetectProject(root)
	if err != nil {
		return err
	}
	if p.ProjectYML == "" && p.Xcodeproj != "" {
		return bumpPBXProject(p.Xcodeproj)
	}
	n, err := strconv.Atoi(p.BuildNumber)
	if err != nil {
		return fail("INVALID_ARGUMENT", "project build number must be numeric", 2)
	}
	_, err = xcodefree.UpdateSettings(root, xcodefree.SettingsPatch{BuildNumber: strconv.Itoa(n + 1)})
	return err
}

func (a *App) discoverRNArchive(ep config.Endpoint, req *asc.ArchiveRequest, scheme string) error {

	base := `"$HOME"/` + quote(strings.TrimPrefix(req.ProjectDir, "~/"))
	out, e := a.ssh(ep, "cd "+base+"/ios && find . -maxdepth 1 \\( -name '*.xcworkspace' -o -name '*.xcodeproj' \\) ! -name 'Pods.*' | sort")
	if e != nil {
		return e
	}
	req.Workspace = ""
	req.Project = ""
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.HasSuffix(line, ".xcworkspace") {
			req.Workspace = "ios/" + filepath.Base(line)
			break
		}
		if strings.HasSuffix(line, ".xcodeproj") {
			req.Project = "ios/" + filepath.Base(line)
		}
	}
	if req.Workspace != "" {
		req.Project = ""
	}
	if req.Workspace == "" && req.Project == "" {
		return fail("OPERATION_FAILED", "prebuild produced no Xcode project", 5)
	}
	if scheme == "" {
		req.Scheme = strings.TrimSuffix(strings.TrimSuffix(filepath.Base(req.Workspace+req.Project), ".xcworkspace"), ".xcodeproj")
		req.AppName = req.Scheme
	}
	return nil
}

func (a *App) releaseMetadata(ep config.Endpoint, req asc.ArchiveRequest) (string, string, error) {
	flag, project := "-project", req.Project
	if req.Workspace != "" {
		flag, project = "-workspace", req.Workspace
	}
	out, err := a.ssh(ep, "cd "+quote(req.ProjectDir)+" && xcodebuild "+flag+" "+quote(project)+" -scheme "+quote(req.Scheme)+" -configuration "+quote(req.Configuration)+" -sdk iphoneos -showBuildSettings -json")
	if err != nil {
		return "", "", err
	}
	var rows []struct {
		BuildSettings map[string]any `json:"buildSettings"`
	}
	if err = json.Unmarshal([]byte(out), &rows); err != nil {
		return "", "", err
	}
	for _, row := range rows {
		v := row.BuildSettings
		bundle, bok := v["PRODUCT_BUNDLE_IDENTIFIER"].(string)
		number, nok := v["CURRENT_PROJECT_VERSION"].(string)
		if bok && nok && bundle != "" && number != "" {
			return bundle, number, nil
		}
	}
	return "", "", fail("OPERATION_FAILED", "release build settings missing bundle ID or build number", 5)
}

func bumpPBXProject(project string) error {
	path := filepath.Join(project, "project.pbxproj")
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}

	re := regexp.MustCompile(`(CURRENT_PROJECT_VERSION\s*=\s*)([0-9]+)(\s*;)`)
	matches := re.FindAllSubmatch(b, -1)
	if len(matches) == 0 {
		return fail("INVALID_ARGUMENT", "Xcode project has no numeric CURRENT_PROJECT_VERSION", 2)
	}
	number, e := strconv.Atoi(string(matches[0][2]))
	if e != nil {
		return e
	}
	for _, m := range matches {
		if string(m[2]) != string(matches[0][2]) {
			return fail("INVALID_ARGUMENT", "Xcode targets have different build numbers; align them before bumping", 2)
		}
	}
	b = re.ReplaceAll(b, []byte("${1}"+strconv.Itoa(number+1)+"${3}"))
	return config.Atomic(path, b)
}

// deployRelease uses the ASC HTTPS API directly, without requiring a guest.
func (a *App) deployRelease(args []string) error {
	op := args[0]
	appID, version, releaseType, buildID, locale, localizationID, displayType, files, dir, groupID, versionID := "", "", "AFTER_APPROVAL", "", "", "", "", "", "", "", ""
	asJSON, list, add := false, false, false
	patch := asc.MetadataPatch{}
	f, err := pipelineParse("deploy "+op, args[1:], func(f *flag.FlagSet) {
		f.BoolVar(&asJSON, "json", false, "JSON output")
		switch op {
		case "metadata":
			f.StringVar(&appID, "app-id", "", "app ID")
			f.StringVar(&version, "version", "", "version")
			f.StringVar(&releaseType, "release-type", releaseType, "release type")
			f.StringVar(&buildID, "build-id", "", "build ID")
			f.StringVar(&locale, "locale", "", "locale")
			f.StringVar(&patch.WhatsNew, "whats-new", "", "what's new")
			f.StringVar(&patch.Description, "description", "", "description")
			f.StringVar(&patch.Keywords, "keywords", "", "keywords")
			f.StringVar(&patch.PromotionalText, "promo", "", "promotional text")
			f.StringVar(&patch.SupportURL, "support-url", "", "support URL")
			f.StringVar(&patch.MarketingURL, "marketing-url", "", "marketing URL")
		case "screenshots":
			f.StringVar(&localizationID, "localization-id", "", "localization ID")
			f.StringVar(&displayType, "display-type", "", "display type")
			f.StringVar(&files, "files", "", "comma-separated PNG paths")
			f.StringVar(&dir, "dir", "", "PNG directory")
		case "groups":
			f.StringVar(&appID, "app-id", "", "app ID")
			f.StringVar(&groupID, "group-id", "", "group ID")
			f.StringVar(&buildID, "build-id", "", "build ID")
			f.BoolVar(&list, "list", false, "list groups")
			f.BoolVar(&add, "add", false, "add build")
		case "submit":
			f.StringVar(&appID, "app-id", "", "app ID")
			f.StringVar(&versionID, "version-id", "", "version ID")
		}
	})
	if err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fail("INVALID_ARGUMENT", "unexpected deploy arguments", 2)
	}
	bad := func(msg string) error { return fail("INVALID_ARGUMENT", msg, 2) }
	paths := []string{}
	switch op {
	case "metadata":
		if appID == "" || version == "" {
			return bad("--app-id and --version are required")
		}
		if releaseType != "MANUAL" && releaseType != "AFTER_APPROVAL" && releaseType != "SCHEDULED" {
			return bad("invalid release type")
		}
		if locale == "" && patch != (asc.MetadataPatch{}) {
			return bad("metadata text requires --locale")
		}
	case "screenshots":
		if localizationID == "" || displayType == "" || (files == "") == (dir == "") {
			return bad("provide --localization-id, --display-type and exactly one of --files or --dir")
		}
		paths = commaList(files)
		if dir != "" {
			entries, e := os.ReadDir(dir)
			if e != nil {
				return e
			}
			for _, entry := range entries {
				if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".png") {
					paths = append(paths, filepath.Join(dir, entry.Name()))
				}
			}
		}
		if len(paths) == 0 {
			return bad("no screenshot files")
		}
		// Validate every file before uploading any of the set.
		for _, path := range paths {
			b, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			if len(b) < 8 || string(b[:8]) != "\x89PNG\r\n\x1a\n" {
				return bad("screenshot must have a PNG signature: " + path)
			}
		}
	case "groups":
		if list == add {
			return bad("provide exactly one of --list or --add")
		}
		if list && appID == "" || add && (groupID == "" || buildID == "") {
			return bad("listing requires --app-id; adding requires --group-id and --build-id")
		}
	case "submit":
		if appID == "" || versionID == "" {
			return bad("--app-id and --version-id are required")
		}
	}
	creds, err := asc.LoadCreds(a.ascPath(), a.Env)
	if err != nil {
		return err
	}
	client := &asc.Client{Creds: creds}
	if a.NewASC != nil {
		client = a.NewASC(creds)
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
	defer cancel()
	switch op {
	case "metadata":
		v, e := client.CreateAppStoreVersion(ctx, appID, version, releaseType)
		if e != nil {
			return e
		}
		if buildID != "" {
			if e = client.AttachBuildToVersion(ctx, v.ID, buildID); e != nil {
				return e
			}
		}
		result := map[string]any{"version": v}
		if locale != "" {
			loc, e := client.UpdateVersionLocalization(ctx, v.ID, locale, patch)
			if e != nil {
				return e
			}
			result["localization"] = loc
		}
		return a.pipelineResult(result, nil, asJSON)
	case "screenshots":
		uploaded := []asc.ScreenshotInfo{}
		for _, path := range paths {
			v, e := client.UploadScreenshot(ctx, localizationID, displayType, path)
			if e != nil {
				return e
			}
			uploaded = append(uploaded, v)
		}
		return a.pipelineResult(uploaded, nil, asJSON)
	case "groups":
		if list {
			v, e := client.ListBetaGroups(ctx, appID)
			return a.pipelineResult(v, e, asJSON)
		}
		e := client.AddBuildToBetaGroup(ctx, groupID, buildID)
		return a.pipelineResult(map[string]string{"group_id": groupID, "build_id": buildID}, e, asJSON)
	default:
		v, e := client.SubmitForAppReview(ctx, appID, versionID)
		return a.pipelineResult(v, e, asJSON)
	}
}
