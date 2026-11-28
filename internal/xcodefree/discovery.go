package xcodefree

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func isSwiftPM(dir string) bool {
	if !strings.HasSuffix(dir, ".swiftpm") {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, "Package.swift"))
	return err == nil && st.Mode().IsRegular()
}

func hasXcodeProject(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "project.yml")); err == nil {
		return true
	}
	for _, pattern := range []string{"*.xcworkspace", "*.xcodeproj"} {
		matches, _ := filepath.Glob(filepath.Join(dir, pattern))
		if len(matches) > 0 {
			return true
		}
	}
	return false
}

func discoverProjectRoot(dir string) (string, error) {
	root := projectRoot(dir)
	if isSwiftPM(dir) {
		return dir, nil
	}
	if hasXcodeProject(root) {
		return root, nil
	}
	var matches []string
	var visit func(string, int) error
	visit = func(current string, depth int) error {
		if isSwiftPM(current) {
			matches = append(matches, current)
			return nil
		}
		if depth > 0 && depth <= 2 && hasXcodeProject(current) {
			workspaces, _ := filepath.Glob(filepath.Join(current, "*.xcworkspace"))
			projects, _ := filepath.Glob(filepath.Join(current, "*.xcodeproj"))
			if len(workspaces) > 1 || len(workspaces) == 0 && len(projects) > 1 {
				return fmt.Errorf("multiple nested Xcode projects found in %s; select a project directory", current)
			}
			matches = append(matches, current)
			return nil
		}
		if depth >= 3 {
			return nil
		}
		entries, err := os.ReadDir(current)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			switch entry.Name() {
			case ".git", "DerivedData", "Pods", "node_modules", ".build", ".blackburn":
				continue
			}
			if err := visit(filepath.Join(current, entry.Name()), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(dir, 0); err != nil {
		return "", err
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("multiple nested iOS projects found; select a project directory")
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	return root, nil
}

func readSwiftPM(s *ProjectSummary, root string) error {
	b, err := os.ReadFile(filepath.Join(root, "Package.swift"))
	if err != nil {
		return err
	}
	s.SwiftPM = root
	s.Name = strings.TrimSuffix(filepath.Base(root), ".swiftpm")
	// shortcut: only literal manifest values are read; use Xcode settings for computed Swift expressions.
	value := func(pattern string) string {
		if m := regexp.MustCompile(pattern).FindSubmatch(b); len(m) > 1 {
			return string(m[1])
		}
		return ""
	}
	if name := value(`(?s)\.iOSApplication\s*\(\s*name\s*:\s*"([^"]+)"`); name != "" {
		s.Name = name
	} else if name := value(`(?s)\bPackage\s*\(\s*name\s*:\s*"([^"]+)"`); name != "" {
		s.Name = name
	}
	s.BundleID = value(`\bbundleIdentifier\s*:\s*"([^"]*)"`)
	s.TeamID = value(`\bteamIdentifier\s*:\s*"([^"]*)"`)
	s.MarketingVersion = value(`\bdisplayVersion\s*:\s*"([^"]*)"`)
	s.BuildNumber = value(`\bbundleVersion\s*:\s*"([^"]*)"`)
	s.DeploymentTarget = value(`\.iOS\s*\(\s*"([^"]*)"`)
	if pkgs, err := listSwiftPMPackages(filepath.Join(root, "Package.swift")); err == nil {
		s.Packages = pkgs
	}
	return nil
}

func summaryRoot(s ProjectSummary) string {
	if s.SwiftPM != "" {
		return s.SwiftPM
	}
	for _, p := range []string{s.ProjectYML, s.Workspace, s.Xcodeproj} {
		if p != "" {
			return filepath.Dir(p)
		}
	}
	return projectRoot(s.Dir)
}
