// Package rn builds React Native and Expo projects on a remote Mac.
package rn

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var ErrNotReactNative = errors.New("directory is not a React Native or Expo project")

type ProjectInfo struct {
	SchemaVersion                                            int
	Dir, Name, DisplayName, Flavor, PackageManager, Lockfile string
	ReactNativeVersion, ExpoVersion                          string
	ExpoSDKMajor                                             int
	IOSDir, Workspace, Project, Scheme, BundleID             string
	NewArchEnabled, HermesEnabled, HasPodfile                bool
}

var nonName = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func sanitized(s string) string {
	s = nonName.ReplaceAllString(s, "")
	if s == "" {
		return "app"
	}
	return s
}
func projectKey(dir string) string {
	h := sha256.Sum256([]byte(filepath.Clean(dir)))
	return fmt.Sprintf("%s-%x", sanitized(filepath.Base(dir)), h[:6])
}
func readJSON(path string, v any) error {
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}

func Detect(dir string) (ProjectInfo, error) {
	abs, e := filepath.Abs(dir)
	if e != nil {
		return ProjectInfo{}, e
	}
	p := ProjectInfo{SchemaVersion: 1, Dir: abs, PackageManager: "npm", HermesEnabled: true}
	var pkg struct {
		Name                          string
		Dependencies, DevDependencies map[string]string
	}
	if e = readJSON(filepath.Join(abs, "package.json"), &pkg); e != nil {
		if os.IsNotExist(e) {
			return p, ErrNotReactNative
		}
		return p, e
	}
	dep := func(k string) (string, bool) {
		if v, ok := pkg.Dependencies[k]; ok {
			return v, true
		}
		v, ok := pkg.DevDependencies[k]
		return v, ok
	}
	var hasRN, hasExpo bool
	p.ReactNativeVersion, hasRN = dep("react-native")
	p.ExpoVersion, hasExpo = dep("expo")
	if !hasRN && !hasExpo {
		return p, ErrNotReactNative
	}
	p.Name = pkg.Name
	major := regexp.MustCompile(`[0-9]+`).FindString(p.ExpoVersion)
	p.ExpoSDKMajor, _ = strconv.Atoi(major)
	for d, n := abs, 0; n <= 4; n++ {
		for _, f := range []struct{ name, pm string }{{"bun.lock", "bun"}, {"bun.lockb", "bun"}, {"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"}, {"package-lock.json", "npm"}} {
			if st, err := os.Stat(filepath.Join(d, f.name)); err == nil && !st.IsDir() {
				p.PackageManager, p.Lockfile = f.pm, filepath.Join(d, f.name)
				break
			}
		}
		if p.Lockfile != "" {
			break
		}
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	var app struct {
		Name, DisplayName string
		Expo              struct {
			Name, Slug, JsEngine string
			NewArchEnabled       *bool
			IOS                  struct{ BundleIdentifier string }
		}
	}
	if e = readJSON(filepath.Join(abs, "app.json"), &app); e != nil && !os.IsNotExist(e) {
		return p, e
	}
	if app.Name != "" {
		p.Name = app.Name
	}
	p.DisplayName = app.DisplayName
	if app.Expo.Slug != "" {
		p.Name = app.Expo.Slug
	}
	if app.Expo.Name != "" {
		p.DisplayName = app.Expo.Name
	}
	p.BundleID = app.Expo.IOS.BundleIdentifier
	if app.Expo.NewArchEnabled != nil {
		p.NewArchEnabled = *app.Expo.NewArchEnabled
	}
	if app.Expo.JsEngine != "" {
		p.HermesEnabled = app.Expo.JsEngine == "hermes"
	}
	ios := filepath.Join(abs, "ios")
	if st, err := os.Stat(ios); err == nil && st.IsDir() {
		p.IOSDir = ios
		entries, err := os.ReadDir(ios)
		if err != nil {
			return p, err
		}
		for _, ent := range entries {
			name := ent.Name()
			if strings.TrimSuffix(name, filepath.Ext(name)) == "Pods" {
				continue
			}
			if strings.HasSuffix(name, ".xcworkspace") && p.Workspace == "" {
				p.Workspace = filepath.Join(ios, name)
			}
			if strings.HasSuffix(name, ".xcodeproj") && p.Project == "" {
				p.Project = filepath.Join(ios, name)
			}
		}
		_, err = os.Stat(filepath.Join(ios, "Podfile"))
		p.HasPodfile = err == nil
		var props map[string]any
		if err = readJSON(filepath.Join(ios, "Podfile.properties.json"), &props); err != nil && !os.IsNotExist(err) {
			return p, err
		}
		if v, ok := props["newArchEnabled"]; ok {
			p.NewArchEnabled = fmt.Sprint(v) == "true"
		}
		if v, ok := props["expo.jsEngine"]; ok {
			p.HermesEnabled = v == "hermes"
		}
		if v, ok := props["hermesEnabled"]; ok {
			p.HermesEnabled = fmt.Sprint(v) == "true"
		}
		err = filepath.WalkDir(ios, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "Pods" || d.Name() == "build" || strings.HasSuffix(d.Name(), ".xcworkspace") || strings.HasSuffix(d.Name(), ".xcodeproj")) {
				return filepath.SkipDir
			}
			if d.Name() != "Info.plist" {
				return nil
			}
			values, err := plistStrings(path)
			if err != nil {
				return err
			}
			if p.BundleID == "" && !strings.Contains(values["CFBundleIdentifier"], "$(") {
				p.BundleID = values["CFBundleIdentifier"]
			}
			if p.DisplayName == "" {
				p.DisplayName = values["CFBundleDisplayName"]
			}
			return nil
		})
		if err != nil {
			return p, err
		}
	}
	p.Flavor = "bare-rn"
	if hasExpo {
		p.Flavor = "expo-managed"
		if p.Workspace != "" || p.Project != "" {
			p.Flavor = "expo-bare"
		}
	}
	p.Scheme = sanitized(p.Name)
	for _, path := range []string{p.Workspace, p.Project} {
		if path != "" {
			p.Scheme = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			break
		}
	}
	return p, nil
}

// shortcut: source Info.plists are XML; resolve build-setting identifiers from the built app on the Mac.
func plistStrings(path string) (map[string]string, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	dec := xml.NewDecoder(f)
	out := map[string]string{}
	key := ""
	for {
		t, e := dec.Token()
		if e == io.EOF {
			return out, nil
		}
		if e != nil {
			return nil, e
		}
		s, ok := t.(xml.StartElement)
		if !ok {
			continue
		}
		if s.Name.Local == "key" {
			if e = dec.DecodeElement(&key, &s); e != nil {
				return nil, e
			}
		}
		if s.Name.Local == "string" {
			var v string
			if e = dec.DecodeElement(&v, &s); e != nil {
				return nil, e
			}
			out[key] = v
		}
	}
}
