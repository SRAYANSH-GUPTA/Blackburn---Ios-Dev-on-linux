package ecosystem

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"blackburn/internal/config"
)

type CIOptions struct {
	Provider, Framework, Branch, Track string
	Force                              bool
}
type CIResult struct {
	Provider, Framework, Path string
	Written                   bool
}

func GenerateCI(dir string, o CIOptions) (CIResult, error) {
	r := CIResult{}
	if o.Provider == "" {
		o.Provider = "github-actions"
	}
	if o.Framework == "" {
		o.Framework = "auto"
	}
	if o.Branch == "" {
		o.Branch = "main"
	}
	if o.Track == "" {
		o.Track = "testflight"
	}
	if o.Provider != "github-actions" && o.Provider != "gitlab-ci" {
		return r, errors.New("provider must be github-actions or gitlab-ci")
	}
	if o.Framework == "auto" {
		o.Framework = "native"
		if _, e := os.Stat(filepath.Join(dir, "pubspec.yaml")); e == nil {
			o.Framework = "flutter"
		} else if !os.IsNotExist(e) {
			return r, e
		} else {
			b, e := os.ReadFile(filepath.Join(dir, "package.json"))
			if e != nil && !os.IsNotExist(e) {
				return r, e
			}
			if e == nil {
				var pkg struct{ Dependencies, DevDependencies map[string]json.RawMessage }
				if e = json.Unmarshal(b, &pkg); e != nil {
					return r, fmt.Errorf("package.json: %w", e)
				}
				for _, deps := range []map[string]json.RawMessage{pkg.Dependencies, pkg.DevDependencies} {
					if deps["react-native"] != nil || deps["expo"] != nil {
						o.Framework = "react-native"
					}
				}
			}
		}
	}
	if !contains([]string{"flutter", "react-native", "native"}, o.Framework) {
		return r, errors.New("unsupported framework")
	}
	if strings.ContainsAny(o.Branch+o.Track, "\x00\r\n") || strings.Contains(o.Branch+o.Track, "${{") {
		return r, errors.New("branch and track must be single-line literal values")
	}
	r.Provider = o.Provider
	r.Framework = o.Framework
	r.Path = filepath.Join(dir, ".github", "workflows", "blackburn-ios.yml")
	if o.Provider == "gitlab-ci" {
		r.Path = filepath.Join(dir, ".gitlab-ci.yml")
	}
	if _, e := os.Lstat(r.Path); e == nil && !o.Force {
		return r, fmt.Errorf("%s already exists (use force to overwrite)", r.Path)
	} else if e != nil && !os.IsNotExist(e) {
		return r, e
	}
	// Both providers require a provisioned Blackburn runner and an SSH macOS endpoint.
	commands := []string{
		"set -eu",
		"umask 077",
		`ASC_KEY_PATH=$(mktemp)`,
		`export ASC_KEY_PATH`,
		`trap 'rm -f -- "$ASC_KEY_PATH"' EXIT`,
		`python3 -c 'import base64,os; open(os.environ["ASC_KEY_PATH"], "wb").write(base64.b64decode(os.environ["ASC_KEY_B64"], validate=True))'`,
		"blackburn toolchain status || blackburn toolchain repair",
		"blackburn project compliance audit",
	}
	switch o.Framework {
	case "flutter":
		commands = append(commands, "flutter pub get", "flutter test", "blackburn build --configuration Release --target device")
	case "react-native":
		commands = append(commands, "npm ci", "npm test -- --runInBand", "blackburn build --configuration Release --target device")
	default:
		commands = append(commands, "blackburn build --configuration Release --target device", "blackburn test")
	}
	commands = append(commands, "blackburn deploy release "+quote("--track="+o.Track))
	secrets := []string{"ASC_KEY_ID", "ASC_ISSUER_ID", "ASC_KEY_B64", "BLACKBURN_KEYCHAIN_PASSWORD", "BLACKBURN_P12_PASSWORD"}
	yamlQuote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	var b strings.Builder
	if o.Provider == "github-actions" {
		b.WriteString("# Requires a provisioned Blackburn self-hosted runner.\nname: Blackburn iOS\non:\n  push:\n    branches: [" + yamlQuote(o.Branch) + "]\n  workflow_dispatch:\npermissions:\n  contents: read\njobs:\n  ios:\n    runs-on: self-hosted\n    env:\n")
		for _, s := range secrets {
			fmt.Fprintf(&b, "      %s: ${{ secrets.%s }}\n", s, s)
		}
		b.WriteString("    steps:\n      - uses: actions/checkout@v4\n      - name: Build, test and deploy iOS\n        shell: bash\n        run: |\n")
		for _, c := range commands {
			b.WriteString("          " + c + "\n")
		}
	} else {
		b.WriteString("# Requires a provisioned runner tagged blackburn.\n# Configure these as masked, protected CI/CD variables:\n")
		for _, s := range secrets {
			b.WriteString("#   " + s + "\n")
		}
		b.WriteString("stages: [release]\nblackburn-ios:\n  stage: release\n  tags: [blackburn]\n  rules:\n    - if: " + yamlQuote("$CI_COMMIT_BRANCH == "+fmt.Sprintf("%q", o.Branch)) + "\n  script:\n")
		for _, c := range commands {
			b.WriteString("    - " + yamlQuote(c) + "\n")
		}
	}
	if e := config.Atomic(r.Path, []byte(b.String())); e != nil {
		return r, e
	}
	r.Written = true
	return r, nil
}
