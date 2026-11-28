package asc

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"blackburn/internal/config"
)

type ExportSpec struct {
	Method, SigningStyle, TeamID string
	UploadSymbols, ManageVersion bool
}

func BuildExportOptionsPlist(spec ExportSpec) ([]byte, error) {
	if spec.Method == "" {
		spec.Method = "app-store-connect"
	}
	switch spec.Method {
	case "app-store-connect", "app-store", "release-testing", "ad-hoc", "debugging", "development", "enterprise", "validation":
	default:
		return nil, fmt.Errorf("unsupported export method %q", spec.Method)
	}
	if spec.SigningStyle == "" {
		spec.SigningStyle = "automatic"
	}
	if spec.SigningStyle != "automatic" && spec.SigningStyle != "manual" {
		return nil, fmt.Errorf("signing style must be automatic or manual")
	}
	var b bytes.Buffer
	b.WriteString(xml.Header + `<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n<plist version=\"1.0\"><dict>\n")
	for _, v := range [][2]string{{"method", spec.Method}, {"signingStyle", spec.SigningStyle}, {"teamID", spec.TeamID}} {
		if v[1] != "" {
			b.WriteString("<key>" + v[0] + "</key><string>")
			if err := xml.EscapeText(&b, []byte(v[1])); err != nil {
				return nil, err
			}
			b.WriteString("</string>\n")
		}
	}
	for _, v := range []struct {
		k string
		v bool
	}{{"uploadSymbols", spec.UploadSymbols}, {"manageAppVersionAndBuildNumber", spec.ManageVersion}} {
		fmt.Fprintf(&b, "<key>%s</key><%t/>\n", v.k, v.v)
	}
	b.WriteString("</dict></plist>\n")
	return b.Bytes(), nil
}

type Deployer struct {
	Run Runner
	Env []string
}
type ArchiveRequest struct {
	Framework, ProjectDir, Project, Workspace, Scheme, Configuration, AppName, OutputDir string
	Export                                                                               ExportSpec
	DryRun                                                                               bool
}
type ArchiveResult struct {
	IPAPath string   `json:"ipa_path"`
	Plan    []string `json:"plan"`
	Output  string   `json:"output,omitempty"`
}
type ValidationResult struct {
	IPA     IPAReport `json:"ipa"`
	Offline bool      `json:"offline"`
	Plan    []string  `json:"plan,omitempty"`
	Output  string    `json:"output,omitempty"`
}
type UploadRequest struct {
	IPAPath, AppID, BuildNumber, Track, ReleaseNotes, Locale string
	Wait, DryRun                                             bool
	PollInterval                                             time.Duration
}
type UploadResult struct {
	IPA    IPAReport `json:"ipa"`
	Build  BuildInfo `json:"build"`
	Plan   []string  `json:"plan"`
	Output string    `json:"output,omitempty"`
}

func keyFilename(c Credentials) (string, error) {
	if c.KeyID == "" || strings.TrimSpace(c.IssuerID) == "" {
		return "", fmt.Errorf("ASC key and issuer IDs are required")
	}
	for _, r := range c.KeyID {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return "", fmt.Errorf("key ID must be alphanumeric")
		}
	}
	return "AuthKey_" + c.KeyID + ".p8", nil
}
func stageKey(ctx context.Context, j *remoteJob, c Credentials) (string, error) {
	name, err := keyFilename(c)
	if err != nil {
		return "", err
	}
	b, err := readKey(c)
	if err != nil {
		return "", err
	}
	return name, j.put(ctx, name, b)
}
func authFlags(c Credentials, keyPath string) string {
	return " -allowProvisioningUpdates -authenticationKeyPath " + keyPath + " " + shellArgs("-authenticationKeyID", c.KeyID, "-authenticationKeyIssuerID", c.IssuerID)
}
func (d Deployer) ArchiveAndExport(ctx context.Context, ep config.Endpoint, creds Credentials, req ArchiveRequest) (result ArchiveResult, err error) {
	if err = endpoint(ep); err != nil {
		return result, err
	}
	name, err := keyFilename(creds)
	if err != nil {
		return result, err
	}
	if req.Framework == "" {
		req.Framework = "native"
	}
	switch req.Framework {
	case "native", "react-native", "flutter":
	default:
		return result, fmt.Errorf("framework must be native, react-native or flutter")
	}
	if req.Framework == "flutter" {
		if req.Scheme == "" {
			req.Scheme = "Runner"
		}
		if req.Workspace == "" && req.Project == "" {
			req.Workspace = "ios/Runner.xcworkspace"
		}
	}
	if req.Scheme == "" || req.ProjectDir == "" {
		return result, fmt.Errorf("guest project directory and scheme are required")
	}
	if (req.Project == "") == (req.Workspace == "") {
		return result, fmt.Errorf("specify exactly one project or workspace")
	}
	if req.AppName == "" {
		req.AppName = req.Scheme
	}
	if filepath.Base(req.AppName) != req.AppName || req.AppName == "." || req.AppName == ".." || strings.ContainsAny(req.AppName, "\r\n\x00") {
		return result, fmt.Errorf("app name must be a filename")
	}
	if req.Configuration == "" {
		req.Configuration = "Release"
	}
	if req.OutputDir == "" {
		req.OutputDir = "."
	}
	if req.Export.TeamID == "" {
		req.Export.TeamID = creds.TeamID
	}
	plist, err := BuildExportOptionsPlist(req.Export)
	if err != nil {
		return result, err
	}
	projectFlag, project := "-project", req.Project
	if req.Workspace != "" {
		projectFlag, project = "-workspace", req.Workspace
	}
	args := shellArgs(projectFlag, project, "-scheme", req.Scheme, "-configuration", req.Configuration, "-destination", "generic/platform=iOS")
	result.IPAPath = filepath.Join(req.OutputDir, req.AppName+".ipa")
	result.Plan = []string{"stage 0600 " + name + " and ExportOptions.plist under ~/.blackburn/secrets/<job>/", "xcodebuild archive " + args + " -allowProvisioningUpdates -authenticationKeyPath <job>/" + name, "xcodebuild -exportArchive; fetch " + req.AppName + ".ipa to " + result.IPAPath, "trap rm -f AuthKey_*.p8 on EXIT; deferred cleanup staging directory"}
	if req.Framework == "flutter" {
		result.Plan = append([]string{"flutter build ios --release --no-codesign"}, result.Plan...)
	}
	if req.DryRun {
		return result, nil
	}
	j, err := newJob(ctx, runner(d.Run, d.Env), ep)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, j.close()) }()
	if _, err = stageKey(ctx, j, creds); err != nil {
		return result, err
	}
	if err = j.put(ctx, "ExportOptions.plist", plist); err != nil {
		return result, err
	}
	body := "cd -- " + quote(req.ProjectDir) + "\n"
	if req.Framework == "flutter" {
		body += "flutter build ios --release --no-codesign\n"
	}
	auth := authFlags(creds, "\"$jobdir/"+name+"\"")
	body += "xcodebuild archive " + args + " -archivePath \"$jobdir/App.xcarchive\"" + auth
	if creds.TeamID != "" {
		body += " " + shellArgs("DEVELOPMENT_TEAM="+creds.TeamID)
	}
	body += "\nxcodebuild -exportArchive -archivePath \"$jobdir/App.xcarchive\" -exportOptionsPlist \"$jobdir/ExportOptions.plist\" -exportPath \"$jobdir/export\"" + auth + "\n"
	result.Output, err = j.script(ctx, body)
	if err != nil {
		return result, err
	}
	if err = os.MkdirAll(req.OutputDir, 0700); err != nil {
		return result, err
	}
	f, e := os.CreateTemp(req.OutputDir, ".blackburn-ipa-*")
	if e != nil {
		return result, e
	}
	tmp := f.Name()
	if e = f.Close(); e != nil {
		os.Remove(tmp)
		return result, e
	}
	defer os.Remove(tmp)
	// Remote quoting is required because scp's legacy transport evaluates paths in a shell.
	remote := ep.SSH + ":" + quote(".blackburn/secrets/"+j.name+"/export/"+req.AppName+".ipa")
	_, err = j.run(ctx, []string{"scp", "-O", "-q", "-o", "BatchMode=yes", "--", remote, tmp}, nil)
	if err != nil {
		return result, err
	}
	st, e := os.Stat(tmp)
	if e != nil {
		return result, e
	}
	if st.Size() == 0 {
		return result, fmt.Errorf("export produced an empty IPA")
	}
	err = os.Rename(tmp, result.IPAPath)
	return result, err
}
func (d Deployer) altool(ctx context.Context, ep config.Endpoint, creds Credentials, ipaPath, action string) (out string, err error) {
	j, err := newJob(ctx, runner(d.Run, d.Env), ep)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, j.close()) }()
	if _, err = stageKey(ctx, j, creds); err != nil {
		return "", err
	}
	if err = j.copy(ctx, "App.ipa", ipaPath); err != nil {
		return "", err
	}
	return j.script(ctx, "chmod 600 \"$jobdir/App.ipa\"\nexport API_PRIVATE_KEYS_DIR=\"$jobdir\"\nxcrun altool "+shellArgs(action)+" -f \"$jobdir/App.ipa\" "+shellArgs("--type", "ios", "--apiKey", creds.KeyID, "--apiIssuer", creds.IssuerID, "--output-format", "json"))
}
func (d Deployer) ValidateRemote(ctx context.Context, ep config.Endpoint, creds Credentials, ipaPath string, offline, dryRun bool) (result ValidationResult, err error) {
	result.Offline = offline
	result.IPA, err = ValidateIPA(ipaPath)
	if err != nil {
		return result, err
	}
	if offline {
		return result, nil
	}
	if err = endpoint(ep); err != nil {
		return result, err
	}
	if _, err = keyFilename(creds); err != nil {
		return result, err
	}
	result.Plan = []string{"stage 0600 App.ipa and AuthKey_" + creds.KeyID + ".p8", "xcrun altool --validate-app -f App.ipa --type ios --apiKey " + creds.KeyID + " --apiIssuer " + creds.IssuerID + " --output-format json", "trap cleanup *.p8 on EXIT; deferred cleanup staged .ipa"}
	if dryRun {
		return result, nil
	}
	result.Output, err = d.altool(ctx, ep, creds, ipaPath, "--validate-app")
	return result, err
}
func (d Deployer) Upload(ctx context.Context, ep config.Endpoint, creds Credentials, client *Client, req UploadRequest) (result UploadResult, err error) {
	result.IPA, err = ValidateIPA(req.IPAPath)
	if err != nil {
		return result, err
	}
	if err = endpoint(ep); err != nil {
		return result, err
	}
	if _, err = keyFilename(creds); err != nil {
		return result, err
	}
	if req.Track != "" && req.Track != "testflight" && req.Track != "appstore" {
		return result, fmt.Errorf("track must be testflight or appstore")
	}
	beta := req.Track == "testflight" && req.ReleaseNotes != ""
	if (req.Wait || beta) && (client == nil || req.AppID == "" || req.BuildNumber == "") {
		return result, fmt.Errorf("build processing or TestFlight review requires ASC client, app ID and build number")
	}
	result.Plan = []string{"stage 0600 App.ipa and AuthKey_" + creds.KeyID + ".p8", "xcrun altool --upload-app -f App.ipa --type ios --apiKey " + creds.KeyID + " --apiIssuer " + creds.IssuerID + " --output-format json", "trap cleanup *.p8 on EXIT; deferred cleanup staged .ipa"}
	if req.Wait {
		result.Plan = append(result.Plan, "wait for VALID build "+req.BuildNumber)
	}
	if beta {
		if !req.Wait {
			builds, e := client.ListBuilds(ctx, req.AppID, "", req.BuildNumber)
			if e != nil {
				return result, e
			}
			for _, b := range builds {
				if b.ProcessingState == "VALID" {
					result.Build = b
					break
				}
			}
			if result.Build.ID == "" {
				return result, fmt.Errorf("uploaded build is not VALID yet; retry with waiting enabled")
			}
		}
		result.Plan = append(result.Plan, "set Beta What's New and submit Beta App Review")
	}
	if req.DryRun {
		return result, nil
	}
	result.Output, err = d.altool(ctx, ep, creds, req.IPAPath, "--upload-app")
	if err != nil {
		return result, err
	}
	if req.Wait {
		result.Build, err = client.WaitForBuildValid(ctx, req.AppID, req.BuildNumber, req.PollInterval)
		if err != nil {
			return result, err
		}
	}
	if beta {
		locale := req.Locale
		if locale == "" {
			locale = "en-US"
		}
		if err = client.SetBetaWhatsNew(ctx, result.Build.ID, locale, req.ReleaseNotes); err != nil {
			return result, err
		}
		err = client.SubmitBetaReview(ctx, result.Build.ID)
	}
	return result, err
}
