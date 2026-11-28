package projectext

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"blackburn/internal/xcodefree"
)

type ComplianceFinding struct{ Severity, Code, Title, Detail, File, SuggestedFix string }
type RequiredReasonHit struct{ Category, ReasonCode, Match, File string }
type ComplianceReport struct {
	SchemaVersion       int
	OK                  bool
	HasPrivacyManifest  bool
	PrivacyManifestPath string
	RequiredAPIs        []RequiredReasonHit
	MissingUsageKeys    []string
	Findings            []ComplianceFinding
	ScannedFiles        int
}

func skipDir(name string) bool {
	switch name {
	case ".git", "node_modules", "Pods", "DerivedData", "build", ".dart_tool":
		return true
	}
	return false
}
func plistValue(p xcodefree.Plist, key string) any {
	for _, entry := range p {
		if entry.Key == key {
			return entry.Value
		}
	}
	return nil
}

var requiredPatterns = []struct {
	category, reason string
	patterns         []string
}{
	{"NSPrivacyAccessedAPICategoryUserDefaults", "CA92.1", []string{`\bUserDefaults\b`, `\bNSUserDefaults\b`, `@AppStorage\b`}},
	{"NSPrivacyAccessedAPICategoryFileTimestamp", "C617.1", []string{`\bcreationDate\b`, `\bmodificationDate\b`, `\bNSURLCreationDateKey\b`, `\bstat\s*\(`, `\blstat\s*\(`}},
	{"NSPrivacyAccessedAPICategoryDiskSpace", "E174.1", []string{`\bvolumeAvailableCapacity\w*`, `\bsystemFreeSize\b`, `\bstatfs\s*\(`}},
	{"NSPrivacyAccessedAPICategorySystemBootTime", "35F9.1", []string{`\bsystemUptime\b`, `\bmach_absolute_time\b`}},
	{"NSPrivacyAccessedAPICategoryActiveKeyboards", "54BD.1", []string{`\bactiveInputModes\b`}},
}
var usagePatterns = []struct {
	key    string
	tokens []string
}{
	{"NSCameraUsageDescription", []string{"AVCaptureDevice", "UIImagePickerController"}},
	{"NSLocationWhenInUseUsageDescription", []string{"CLLocationManager"}},
	{"NSPhotoLibraryUsageDescription", []string{"PHPhotoLibrary"}},
	{"NSContactsUsageDescription", []string{"CNContactStore"}},
	{"NSHealthShareUsageDescription", []string{"HKHealthStore"}},
}

// AuditCompliance is a source-pattern audit; matches require review in their actual API-use context.
func AuditCompliance(dir string) (ComplianceReport, error) {
	r := ComplianceReport{SchemaVersion: 1, OK: true, RequiredAPIs: []RequiredReasonHit{}, MissingUsageKeys: []string{}, Findings: []ComplianceFinding{}}
	root := rootDir(dir)
	p, e := xcodefree.DetectProject(dir)
	if e != nil {
		return r, e
	}
	usage := map[string]string{}
	oauth := ""
	manifests := []string{}
	icons := []string{}
	compiled := make([][]*regexp.Regexp, len(requiredPatterns))
	for i, spec := range requiredPatterns {
		for _, pattern := range spec.patterns {
			compiled[i] = append(compiled[i], regexp.MustCompile(pattern))
		}
	}
	e = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "PrivacyInfo.xcprivacy" {
			manifests = append(manifests, path)
		}
		if strings.Contains(filepath.ToSlash(path), ".appiconset/") && strings.EqualFold(filepath.Ext(path), ".png") {
			icons = append(icons, path)
		}
		switch filepath.Ext(path) {
		case ".swift", ".m", ".mm", ".h", ".dart", ".ts", ".tsx", ".js":
		default:
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		r.ScannedFiles++
		source := string(b)
		for i, spec := range requiredPatterns {
			for _, pattern := range compiled[i] {
				if match := pattern.FindString(source); match != "" {
					r.RequiredAPIs = append(r.RequiredAPIs, RequiredReasonHit{spec.category, spec.reason, match, path})
				}
			}
		}
		for _, spec := range usagePatterns {
			for _, token := range spec.tokens {
				if strings.Contains(source, token) {
					if usage[spec.key] == "" {
						usage[spec.key] = path
					}
				}
			}
		}
		for _, token := range []string{"GIDSignIn", "FBSDKLoginKit", "AuthenticationServices", "OAuth", "oauth"} {
			if strings.Contains(source, token) && oauth == "" {
				oauth = path
			}
		}
		return nil
	})
	if e != nil {
		return r, e
	}
	add := func(severity, code, title, detail, file, fix string) {
		r.Findings = append(r.Findings, ComplianceFinding{severity, code, title, detail, file, fix})
		if severity == "error" {
			r.OK = false
		}
	}
	declared := map[string]map[string]bool{}
	preferred := filepath.Join(root, "Resources", "PrivacyInfo.xcprivacy")
	for _, path := range manifests {
		r.HasPrivacyManifest = true
		if r.PrivacyManifestPath == "" || path == preferred {
			r.PrivacyManifestPath = path
		}
		manifest, err := xcodefree.ReadPlist(path)
		if err != nil {
			add("error", "invalid-privacy-manifest", "Invalid privacy manifest", err.Error(), path, "Convert to a valid XML1 plist.")
			continue
		}
		raw := plistValue(manifest, "NSPrivacyAccessedAPITypes")
		items, ok := raw.([]any)
		if raw != nil && !ok {
			add("error", "invalid-privacy-api-types", "Invalid required reason API declarations", "NSPrivacyAccessedAPITypes must be an array.", path, "Use dictionaries containing category and reason arrays.")
			continue
		}
		for _, item := range items {
			dict, ok := item.(xcodefree.Plist)
			if !ok {
				add("error", "invalid-privacy-api-entry", "Invalid API declaration", "Expected a dictionary.", path, "Use category and reason keys.")
				continue
			}
			category := xcodefree.GetString(dict, "NSPrivacyAccessedAPIType")
			if declared[category] == nil {
				declared[category] = map[string]bool{}
			}
			for _, reason := range xcodefree.GetStringSlice(dict, "NSPrivacyAccessedAPITypeReasons") {
				declared[category][reason] = true
			}
		}
	}
	if len(r.RequiredAPIs) > 0 && !r.HasPrivacyManifest {
		add("error", "missing-privacy-manifest", "Privacy manifest is missing", "Sources reference Required Reason APIs.", preferred, "Generate and review PrivacyInfo.xcprivacy.")
	}
	missing := map[string]bool{}
	for _, hit := range r.RequiredAPIs {
		if !declared[hit.Category][hit.ReasonCode] && !missing[hit.Category] {
			missing[hit.Category] = true
			add("error", "undeclared-required-reason-api", "Required Reason API is undeclared", hit.Category+" requires review of reason "+hit.ReasonCode+".", hit.File, "Declare an applicable approved reason in PrivacyInfo.xcprivacy.")
		}
	}
	info, err := xcodefree.ReadPlist(p.InfoPlist)
	if err != nil && !os.IsNotExist(err) {
		return r, err
	}
	for _, spec := range usagePatterns {
		if file := usage[spec.key]; file != "" && strings.TrimSpace(xcodefree.GetString(info, spec.key)) == "" {
			r.MissingUsageKeys = append(r.MissingUsageKeys, spec.key)
			add("error", "missing-usage-description", "Privacy usage description is missing", spec.key+" is required by referenced APIs.", file, "Add a meaningful "+spec.key+" to "+p.InfoPlist+".")
		}
	}
	sort.Strings(r.MissingUsageKeys)
	if plistValue(info, "ITSAppUsesNonExemptEncryption") == nil {
		add("warning", "missing-encryption-declaration", "Encryption declaration is missing", "ITSAppUsesNonExemptEncryption is absent.", p.InfoPlist, "Declare whether the app uses non-exempt encryption.")
	}
	ent, err := xcodefree.ReadPlist(p.Entitlements)
	if err != nil && !os.IsNotExist(err) {
		return r, err
	}
	if oauth != "" && len(xcodefree.GetStringSlice(ent, "com.apple.developer.applesignin")) == 0 {
		add("warning", "missing-sign-in-with-apple", "Review Sign in with Apple requirements", "Authentication or OAuth references found without a Sign in with Apple entitlement.", oauth, "Review the sign-in flow and enable Sign in with Apple where required.")
	}
	for _, path := range icons {
		alpha, err := iconHasAlpha(path)
		if err != nil {
			return r, err
		}
		if alpha {
			add("error", "app-icon-alpha", "App Store icon contains transparency", "The 1024x1024 icon has pixels with alpha below 255.", path, "Flatten the app icon onto an opaque background.")
		}
	}
	return r, nil
}
func iconHasAlpha(path string) (bool, error) {
	f, e := os.Open(path)
	if e != nil {
		return false, e
	}
	defer f.Close()
	cfg, e := png.DecodeConfig(f)
	if e != nil {
		return false, e
	}
	if cfg.Width != 1024 || cfg.Height != 1024 {
		return false, nil
	}
	if _, e = f.Seek(0, 0); e != nil {
		return false, e
	}
	img, e := png.Decode(f)
	if e != nil {
		return false, e
	}
	for y := 0; y < 1024; y++ {
		for x := 0; x < 1024; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a < 65535 {
				return true, nil
			}
		}
	}
	return false, nil
}
func GeneratePrivacyManifest(dir string, report ComplianceReport) (string, error) {
	categories := map[string]map[string]bool{}
	for _, hit := range report.RequiredAPIs {
		if hit.Category == "" || hit.ReasonCode == "" {
			return "", fmt.Errorf("required API category and reason must be nonempty")
		}
		if categories[hit.Category] == nil {
			categories[hit.Category] = map[string]bool{}
		}
		categories[hit.Category][hit.ReasonCode] = true
	}
	names := []string{}
	for category := range categories {
		names = append(names, category)
	}
	sort.Strings(names)
	types := []any{}
	for _, category := range names {
		reasons := []string{}
		for reason := range categories[category] {
			reasons = append(reasons, reason)
		}
		sort.Strings(reasons)
		types = append(types, xcodefree.Plist{{Key: "NSPrivacyAccessedAPIType", Value: category}, {Key: "NSPrivacyAccessedAPITypeReasons", Value: reasons}})
	}
	manifest := xcodefree.Plist{{Key: "NSPrivacyTracking", Value: false}, {Key: "NSPrivacyTrackingDomains", Value: []any{}}, {Key: "NSPrivacyCollectedDataTypes", Value: []any{}}, {Key: "NSPrivacyAccessedAPITypes", Value: types}}
	path := filepath.Join(rootDir(dir), "Resources", "PrivacyInfo.xcprivacy")
	return path, xcodefree.WritePlist(path, manifest)
}
