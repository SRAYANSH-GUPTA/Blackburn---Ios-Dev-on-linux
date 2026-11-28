package asc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"blackburn/internal/config"
)

type Runner func(ctx context.Context, args, env []string) (string, error)
type KeychainManager struct {
	Run Runner
	Env []string
}
type SigningStatusReport struct {
	Keychain   string   `json:"keychain"`
	Identities []string `json:"identities"`
	Profiles   []string `json:"profiles"`
	Output     string   `json:"output,omitempty"`
	Plan       []string `json:"plan,omitempty"`
}
type SyncProvisioningOpts struct {
	Method       string
	Credentials  Credentials
	BundleID     string
	KeychainName string
	KeychainPass string
	ReadOnly     bool
	DryRun       bool
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func shellArgs(args ...string) string {
	out := make([]string, len(args))
	for i, s := range args {
		out[i] = quote(s)
	}
	return strings.Join(out, " ")
}
func runner(run Runner, env []string) Runner {
	if env == nil {
		env = os.Environ()
	}
	return func(ctx context.Context, args, _ []string) (string, error) {
		if run != nil {
			return run(ctx, args, env)
		}
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		cmd.Env = env
		b, e := cmd.CombinedOutput()
		if e != nil {
			return string(b), fmt.Errorf("%s failed: %w", args[0], e)
		}
		return string(b), nil
	}
}
func endpoint(ep config.Endpoint) error {
	if ep.Provider != "macbox" && ep.Provider != "remote-mac" {
		return fmt.Errorf("signing requires a macOS endpoint")
	}
	if ep.SSH == "" || strings.HasPrefix(ep.SSH, "-") || strings.ContainsAny(ep.SSH, " \t\r\n\x00") {
		return fmt.Errorf("invalid SSH endpoint")
	}
	return nil
}
func ssh(ctx context.Context, run Runner, ep config.Endpoint, script string) (string, error) {
	if err := endpoint(ep); err != nil {
		return "", err
	}
	return run(ctx, []string{"ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", ep.SSH, script}, nil)
}
func keychain(name string) (string, error) {
	if name == "" {
		name = "blackburn-build.keychain-db"
	}
	if filepath.Base(name) != name || name == "." || name == ".." || strings.ContainsAny(name, "\r\n\x00") || len(name) > 160 {
		return "", fmt.Errorf("keychain name must be a filename")
	}
	return name, nil
}
func password(s string) error {
	if strings.ContainsAny(s, "\r\n\x00") || len(s) > 512 {
		return fmt.Errorf("password must be at most 512 bytes without line breaks or NUL")
	}
	return nil
}

// Each job has its own private directory; deferred SSH cleanup also runs after cancellation.
type remoteJob struct {
	run         Runner
	ep          config.Endpoint
	local, name string
}

func newJob(ctx context.Context, run Runner, ep config.Endpoint) (*remoteJob, error) {
	if err := endpoint(ep); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "blackburn-asc-")
	if err != nil {
		return nil, err
	}
	j := &remoteJob{run: run, ep: ep, local: dir, name: filepath.Base(dir)}
	_, err = ssh(ctx, run, ep, "umask 077; mkdir -p \"$HOME/.blackburn/secrets\" && mkdir -m 700 "+j.remote(""))
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return j, nil
}
func (j *remoteJob) remote(name string) string {
	return "\"$HOME/.blackburn/secrets/" + j.name + "/" + name + "\""
}
func (j *remoteJob) put(ctx context.Context, name string, b []byte) error {
	p := filepath.Join(j.local, name)
	if err := os.WriteFile(p, b, 0600); err != nil {
		return err
	}
	return j.copy(ctx, name, p)
}
func (j *remoteJob) copy(ctx context.Context, name, p string) error {
	abs, err := filepath.Abs(p)
	if err != nil {
		return err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("staged input must be a regular file")
	}
	// scp retains the private local mode; the remote directory itself is 0700.
	_, err = j.run(ctx, []string{"scp", "-q", "-o", "BatchMode=yes", "--", abs, j.ep.SSH + ":.blackburn/secrets/" + j.name + "/" + name}, nil)
	return err
}
func (j *remoteJob) script(ctx context.Context, body string) (string, error) {
	script := "#!/bin/bash\nset -euo pipefail\nset +x\numask 077\njobdir=" + j.remote("") + "\ntrap 'rm -f \"$jobdir\"/*.p8 \"$jobdir\"/*.p12 \"$jobdir/secrets.env\" \"$jobdir/App.ipa\"' EXIT\n" + body + "\n"
	if err := j.put(ctx, "job.sh", []byte(script)); err != nil {
		return "", err
	}
	return ssh(ctx, j.run, j.ep, "/bin/bash "+j.remote("job.sh"))
}
func (j *remoteJob) close() error {
	defer os.RemoveAll(j.local)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err := ssh(ctx, j.run, j.ep, "rm -f "+j.remote("")+"*.p8"+"; rm -rf "+j.remote(""))
	return err
}
func secretEnv(values map[string]string) []byte {
	var b strings.Builder
	for k, v := range values {
		b.WriteString(k + "=" + quote(v) + "\n")
	}
	return []byte(b.String())
}

const securityStdin = `
# One command per process preserves its exit status and keeps passwords out of ps.
sec() {
 local LC_ALL=C line='' arg
 for arg in "$@"; do
  arg="${arg//\\/\\\\}"
  arg="${arg//\"/\\\"}"
  line+="\"$arg\" "
 done
 [ "${#line}" -lt 4095 ] || { echo 'security input too long' >&2; return 1; }
 printf '%s\n' "$line" | /usr/bin/security -i
}
`
const statusScript = `security find-identity -v -p codesigning "$kc"
printf '\nBLACKBURN_PROFILES\n'
for d in "$HOME/Library/Developer/Xcode/UserData/Provisioning Profiles" "$HOME/Library/MobileDevice/Provisioning Profiles"; do
 if [ -d "$d" ]; then find "$d" -type f -name '*.mobileprovision' -print; fi
done`

func parseStatus(name, out string) SigningStatusReport {
	r := SigningStatusReport{Keychain: name, Output: out, Identities: []string{}, Profiles: []string{}}
	profile := false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "BLACKBURN_PROFILES" {
			profile = true
			continue
		}
		if profile && line != "" {
			r.Profiles = append(r.Profiles, line)
		} else if strings.Contains(line, ") ") && strings.Contains(line, "\"") {
			r.Identities = append(r.Identities, line)
		}
	}
	return r
}
func (k KeychainManager) SigningStatus(ctx context.Context, ep config.Endpoint, keychainName string) (SigningStatusReport, error) {
	name, err := keychain(keychainName)
	if err != nil {
		return SigningStatusReport{}, err
	}
	out, err := ssh(ctx, runner(k.Run, k.Env), ep, "/bin/bash -c "+quote("set -euo pipefail\nkc=\"$HOME/Library/Keychains/\""+quote(name)+"\n"+statusScript))
	return parseStatus(name, out), err
}
func (k KeychainManager) InitKeychain(ctx context.Context, ep config.Endpoint, keychainName, keychainPass string, dryRun bool) (plan []string, err error) {
	name, err := keychain(keychainName)
	if err != nil {
		return nil, err
	}
	if err = endpoint(ep); err != nil {
		return nil, err
	}
	if err = password(keychainPass); err != nil {
		return nil, err
	}
	plan = []string{"stage 0600 secrets.env; passwords via security -i stdin", "create ~/Library/Keychains/" + name + " if absent", "security set-keychain-settings -lut 21600; preserve user search list", "trap cleanup staged secrets on EXIT"}
	if dryRun {
		return plan, nil
	}
	j, err := newJob(ctx, runner(k.Run, k.Env), ep)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, j.close()) }()
	if err = j.put(ctx, "secrets.env", secretEnv(map[string]string{"KEYCHAIN_PASSWORD": keychainPass})); err != nil {
		return nil, err
	}
	body := "source \"$jobdir/secrets.env\"\nkc=\"$HOME/Library/Keychains/\"" + quote(name) + "\n" + securityStdin + `
old=()
while IFS= read -r line; do
 line="${line#*\"}"; line="${line%\"*}"; [ -z "$line" ] || old+=("$line")
done < <(security list-keychains -d user)
restore() {
 local status=$?
 rm -f "$jobdir/secrets.env"
 if [ "$status" -ne 0 ]; then security list-keychains -d user -s "${old[@]}"; fi
 return "$status"
}
trap restore EXIT
mkdir -p "$HOME/Library/Keychains"
if [ ! -e "$kc" ]; then sec create-keychain -p "$KEYCHAIN_PASSWORD" "$kc"; fi
security set-keychain-settings -lut 21600 "$kc"
sec unlock-keychain -p "$KEYCHAIN_PASSWORD" "$kc"
listed=false
for item in "${old[@]}"; do if [ "$item" = "$kc" ]; then listed=true; fi; done
if [ "$listed" = false ]; then security list-keychains -d user -s "${old[@]}" "$kc"; fi
`
	_, err = j.script(ctx, body)
	return plan, err
}
func (k KeychainManager) ImportP12(ctx context.Context, ep config.Endpoint, p12Path, keychainName, keychainPass, p12Pass string, dryRun bool) (report SigningStatusReport, err error) {
	name, err := keychain(keychainName)
	if err != nil {
		return report, err
	}
	if err = endpoint(ep); err != nil {
		return report, err
	}
	for _, v := range []string{keychainPass, p12Pass} {
		if err = password(v); err != nil {
			return report, err
		}
	}
	report.Keychain = name
	report.Plan = []string{"stage certificate.p12 and secrets.env with mode 0600", "security import -f pkcs12 -T /usr/bin/codesign -T /usr/bin/security via stdin", "security set-key-partition-list -S apple-tool:,apple:,codesign: -s via stdin", "security find-identity -v -p codesigning; trap cleanup *.p12 secrets.env on EXIT"}
	if dryRun {
		return report, nil
	}
	j, err := newJob(ctx, runner(k.Run, k.Env), ep)
	if err != nil {
		return report, err
	}
	defer func() { err = errors.Join(err, j.close()) }()
	b, e := os.ReadFile(p12Path)
	if e != nil {
		return report, e
	}
	if len(b) == 0 {
		return report, fmt.Errorf("empty P12 file")
	}
	if err = j.put(ctx, "certificate.p12", b); err != nil {
		return report, err
	}
	if err = j.put(ctx, "secrets.env", secretEnv(map[string]string{"KEYCHAIN_PASSWORD": keychainPass, "P12_PASSWORD": p12Pass})); err != nil {
		return report, err
	}
	out, err := j.script(ctx, "source \"$jobdir/secrets.env\"\nkc=\"$HOME/Library/Keychains/\""+quote(name)+"\n"+securityStdin+`
sec unlock-keychain -p "$KEYCHAIN_PASSWORD" "$kc"
sec import "$jobdir/certificate.p12" -k "$kc" -P "$P12_PASSWORD" -f pkcs12 -T /usr/bin/codesign -T /usr/bin/security
sec set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$KEYCHAIN_PASSWORD" "$kc" >/dev/null
`+statusScript)
	result := parseStatus(name, out)
	result.Plan = report.Plan
	return result, err
}
func (k KeychainManager) SyncProvisioning(ctx context.Context, ep config.Endpoint, opts SyncProvisioningOpts) (plan []string, err error) {
	if err = endpoint(ep); err != nil {
		return nil, err
	}
	name, err := keychain(opts.KeychainName)
	if err != nil {
		return nil, err
	}
	if err = password(opts.KeychainPass); err != nil {
		return nil, err
	}
	switch opts.Method {
	case "auto", "match", "sigh":
	default:
		return nil, fmt.Errorf("provisioning method must be auto, match or sigh")
	}
	plan = []string{"stage ASC_KEY_ID, ASC_ISSUER_ID, ASC_KEY_PATH and BUILD_KEYCHAIN_PATH in 0600 secrets.env", "run " + opts.Method + " provisioning; trap cleanup AuthKey_*.p8 secrets.env on EXIT"}
	if opts.DryRun {
		return plan, nil
	}
	b, err := readKey(opts.Credentials)
	if err != nil {
		return nil, err
	}
	j, err := newJob(ctx, runner(k.Run, k.Env), ep)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, j.close()) }()
	if err = j.put(ctx, "AuthKey.p8", b); err != nil {
		return nil, err
	}
	if err = j.put(ctx, "secrets.env", secretEnv(map[string]string{"ASC_KEY_ID": opts.Credentials.KeyID, "ASC_ISSUER_ID": opts.Credentials.IssuerID, "KEYCHAIN_PASSWORD": opts.KeychainPass, "APP_IDENTIFIER": opts.BundleID})); err != nil {
		return nil, err
	}
	body := "set -a\nsource \"$jobdir/secrets.env\"\nASC_KEY_PATH=\"$jobdir/AuthKey.p8\"\nBUILD_KEYCHAIN_PATH=\"$HOME/Library/Keychains/\"" + quote(name) + "\nset +a\n"
	if opts.Method == "auto" {
		body += `xcode-select -p
xcrun --find xcodebuild
xcodebuild -help >"$jobdir/xcode-help" 2>&1
grep -q -- '-allowProvisioningUpdates' "$jobdir/xcode-help"
grep -q -- '-authenticationKeyPath' "$jobdir/xcode-help"
security find-identity -v -p codesigning "$BUILD_KEYCHAIN_PATH"
`
	} else {
		if opts.BundleID == "" {
			return nil, fmt.Errorf("bundle ID is required for fastlane provisioning")
		}
		lane := `lane :signing do
 api = app_store_connect_api_key(key_id: ENV.fetch('ASC_KEY_ID'), issuer_id: ENV.fetch('ASC_ISSUER_ID'), key_filepath: ENV.fetch('ASC_KEY_PATH'))
`
		if opts.Method == "match" {
			lane += fmt.Sprintf(" match(type: 'appstore', app_identifier: ENV.fetch('APP_IDENTIFIER'), api_key: api, readonly: %t, keychain_name: ENV.fetch('BUILD_KEYCHAIN_PATH'), keychain_password: ENV.fetch('KEYCHAIN_PASSWORD'))\n", opts.ReadOnly)
		} else {
			lane += ` cert(api_key: api, keychain_path: ENV.fetch('BUILD_KEYCHAIN_PATH'), keychain_password: ENV.fetch('KEYCHAIN_PASSWORD'))
 sigh(api_key: api, app_identifier: ENV.fetch('APP_IDENTIFIER'))
`
		}
		lane += "end\n"
		if err = j.put(ctx, "Fastfile", []byte(lane)); err != nil {
			return nil, err
		}
		body += "mkdir -p \"$jobdir/fastlane\"\nmv \"$jobdir/Fastfile\" \"$jobdir/fastlane/Fastfile\"\ncd \"$jobdir\"\nfastlane signing\n"
	}
	_, err = j.script(ctx, body)
	return plan, err
}
