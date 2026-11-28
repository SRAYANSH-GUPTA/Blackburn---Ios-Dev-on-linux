package xcodefree

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type CapabilitySpec struct {
	ID, Name, Key, File string
	Array               bool
}
type ActiveCapability struct {
	ID, Name string
	Values   []string
}

func Catalog() []CapabilitySpec {
	return []CapabilitySpec{
		{"push-notifications", "Push Notifications", "aps-environment", "entitlements", false},
		{"sign-in-with-apple", "Sign in with Apple", "com.apple.developer.applesignin", "entitlements", true},
		{"app-groups", "App Groups", "com.apple.security.application-groups", "entitlements", true},
		{"associated-domains", "Associated Domains", "com.apple.developer.associated-domains", "entitlements", true},
		{"keychain-sharing", "Keychain Sharing", "keychain-access-groups", "entitlements", true},
		{"background-modes", "Background Modes", "UIBackgroundModes", "info", true},
		{"icloud", "iCloud", "com.apple.developer.icloud-container-identifiers", "entitlements", true},
		{"healthkit", "HealthKit", "com.apple.developer.healthkit", "entitlements", false},
		{"in-app-purchase", "In-App Purchase", "StoreKit.framework", "project", false},
	}
}
func projectRoot(dir string) string {
	for _, marker := range []string{"project.yml", "Config", "Resources"} {
		if _, e := os.Stat(filepath.Join(dir, marker)); e == nil {
			return dir
		}
	}
	if st, e := os.Stat(filepath.Join(dir, "ios")); e == nil && st.IsDir() {
		return filepath.Join(dir, "ios")
	}
	return dir
}
func safeProjectPath(dir, rel string) (string, error) {
	rel = strings.ReplaceAll(rel, "$(SRCROOT)", ".")
	rel = strings.ReplaceAll(rel, "${SRCROOT}", ".")
	rel = strings.ReplaceAll(rel, "$(PROJECT_DIR)", ".")
	rel = strings.Trim(rel, `"`)
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("project path must be relative: %s", rel)
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || strings.Contains(clean, "$(") {
		return "", fmt.Errorf("unresolved or escaping project path %s", rel)
	}
	return filepath.Join(dir, clean), nil
}
func projectPaths(dir string) (info, ent string, err error) {
	dir = projectRoot(dir)
	info = filepath.Join(dir, "Resources", "Info.plist")
	ent = filepath.Join(dir, "Resources", "App.entitlements")
	settings, e := ParseAllXcconfigDir(filepath.Join(dir, "Config"))
	if e != nil {
		return "", "", e
	}
	lines, e := projectLines(dir)
	if e != nil && !os.IsNotExist(e) {
		return "", "", e
	}
	if e := mergeYAMLSettings(lines, settings); e != nil {
		return "", "", e
	}
	for _, pair := range []struct {
		key string
		dst *string
	}{{"INFOPLIST_FILE", &info}, {"CODE_SIGN_ENTITLEMENTS", &ent}} {
		if v := settings[pair.key]; v != "" {
			p, e := safeProjectPath(dir, v)
			if e != nil {
				return "", "", e
			}
			*pair.dst = p
		}
	}
	// XcodeGen also accepts info/entitlements path blocks.
	appStart, appEnd, appErr := appTarget(lines)
	if appErr != nil {
		appStart = -1
		appEnd = 0
	}
	for i := appStart + 1; i < appEnd; i++ {
		l := lines[i]
		k, _, ok := yamlKey(l)
		if !ok || (k != "info" && k != "entitlements") {
			continue
		}
		end := block(lines, i)
		for j := i + 1; j < end; j++ {
			pk, v, _ := yamlKey(lines[j])
			if pk == "path" {
				p, e := safeProjectPath(dir, yamlScalar(v))
				if e != nil {
					return "", "", e
				}
				if k == "info" {
					info = p
				} else {
					ent = p
				}
				break
			}
		}
	}
	if _, e := os.Stat(info); os.IsNotExist(e) && settings["INFOPLIST_FILE"] == "" {
		matches, _ := filepath.Glob(filepath.Join(dir, "*", "Info.plist"))
		if len(matches) == 1 {
			info = matches[0]
		}
	}
	if _, e := os.Stat(ent); os.IsNotExist(e) && settings["CODE_SIGN_ENTITLEMENTS"] == "" {
		matches, _ := filepath.Glob(filepath.Join(dir, "*", "*.entitlements"))
		if len(matches) == 1 {
			ent = matches[0]
		}
	}
	return info, ent, nil
}
func optionalPlist(path string) (Plist, error) {
	p, e := ReadPlist(path)
	if os.IsNotExist(e) {
		return Plist{}, nil
	}
	return p, e
}
func capSpec(id string) (CapabilitySpec, error) {
	for _, s := range Catalog() {
		if s.ID == id {
			return s, nil
		}
	}
	return CapabilitySpec{}, fmt.Errorf("unknown capability %q", id)
}
func capValue(id, value string) string {
	switch id {
	case "app-groups":
		if value != "" && !strings.HasPrefix(value, "group.") {
			return "group." + value
		}
	case "keychain-sharing":
		if value != "" && !strings.HasPrefix(value, "$(AppIdentifierPrefix)") {
			return "$(AppIdentifierPrefix)" + value
		}
	case "icloud":
		if value != "" && !strings.HasPrefix(value, "iCloud.") {
			return "iCloud." + value
		}
	}
	return value
}
func AddCapability(dir, capID, value string) error { return changeCapability(dir, capID, value, true) }
func RemoveCapability(dir, capID, value string) error {
	return changeCapability(dir, capID, value, false)
}
func changeCapability(dir, id, value string, add bool) error {
	s, e := capSpec(id)
	if e != nil {
		return e
	}
	dir = projectRoot(dir)
	if s.File == "project" {
		lines, e := projectLines(dir)
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		if e = validateDependencies(lines); e != nil {
			return e
		}
		lines = removeDependency(lines, "sdk", "StoreKit.framework")
		if add {
			lines, e = addDependency(lines, "sdk", "StoreKit.framework", "")
			if e != nil {
				return e
			}
		}
		return saveProject(dir, lines)
	}
	info, ent, e := projectPaths(dir)
	if e != nil {
		return e
	}
	path := ent
	if s.File == "info" {
		path = info
	}
	p, e := optionalPlist(path)
	if e != nil {
		return e
	}
	value = capValue(id, value)
	if !add {
		if s.Array && value != "" {
			RemoveStringInArray(&p, s.Key, value)
		} else {
			DeleteKey(&p, s.Key)
		}
		if id == "icloud" && plistValue(p, s.Key) == nil {
			DeleteKey(&p, "com.apple.developer.ubiquity-kvstore-identifier")
			DeleteKey(&p, "com.apple.developer.icloud-services")
		}
		return WritePlist(path, p)
	}
	switch id {
	case "push-notifications":
		if value == "" {
			value = "development"
		}
		if value != "development" && value != "production" {
			return fmt.Errorf("aps-environment must be development or production")
		}
		SetValue(&p, s.Key, value)
	case "sign-in-with-apple":
		EnsureStringInArray(&p, s.Key, "Default")
	case "healthkit":
		SetValue(&p, s.Key, true)
		ip, e := optionalPlist(info)
		if e != nil {
			return e
		}
		for k, v := range map[string]string{"NSHealthShareUsageDescription": "This app reads health data with your permission.", "NSHealthUpdateUsageDescription": "This app saves health data with your permission."} {
			if plistValue(ip, k) == nil {
				SetValue(&ip, k, v)
			}
		}
		if e = WritePlist(info, ip); e != nil {
			return e
		}
	case "icloud":
		if value == "" {
			value = "iCloud.$(PRODUCT_BUNDLE_IDENTIFIER)"
		}
		EnsureStringInArray(&p, s.Key, value)
		SetValue(&p, "com.apple.developer.ubiquity-kvstore-identifier", "$(TeamIdentifierPrefix)$(PRODUCT_BUNDLE_IDENTIFIER)")
		EnsureStringInArray(&p, "com.apple.developer.icloud-services", "CloudDocuments")
	default:
		if id == "keychain-sharing" && value == "" {
			value = "$(AppIdentifierPrefix)$(PRODUCT_BUNDLE_IDENTIFIER)"
		}
		if value != "" {
			EnsureStringInArray(&p, s.Key, value)
		} else if plistValue(p, s.Key) == nil {
			SetValue(&p, s.Key, []string{})
		}
	}
	return WritePlist(path, p)
}
func ListCapabilities(dir string) ([]ActiveCapability, error) {
	info, ent, e := projectPaths(dir)
	if e != nil {
		return nil, e
	}
	ip, e := optionalPlist(info)
	if e != nil {
		return nil, e
	}
	ep, e := optionalPlist(ent)
	if e != nil {
		return nil, e
	}
	lines, e := projectLines(projectRoot(dir))
	if e != nil && !os.IsNotExist(e) {
		return nil, e
	}
	out := []ActiveCapability{}
	for _, s := range Catalog() {
		p := ep
		if s.File == "info" {
			p = ip
		}
		present := plistValue(p, s.Key) != nil
		values := GetStringSlice(p, s.Key)
		if v := GetString(p, s.Key); v != "" {
			values = []string{v}
		}
		if s.File == "project" {
			present = false
			for _, l := range lines {
				k, v, ok := yamlKey(strings.TrimSpace(l))
				if ok && k == "- sdk" && yamlScalar(v) == s.Key {
					present = true
				}
			}
		}
		if present {
			out = append(out, ActiveCapability{s.ID, s.Name, values})
		}
	}
	return out, nil
}
