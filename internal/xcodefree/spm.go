package xcodefree

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"blackburn/internal/config"
)

type SPMPackage struct{ Name, URL, Requirement, Product string }

var packageName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func yamlQuote(s string) string { b, _ := json.Marshal(s); return string(b) }
func yamlScalar(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, `"`) {
		var v string
		if json.Unmarshal([]byte(s), &v) == nil {
			return v
		}
	}
	if strings.HasPrefix(s, "'") && strings.HasSuffix(s, "'") {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	if i := strings.Index(s, " #"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}
func indent(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }
func yamlKey(s string) (string, string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "#") {
		return "", "", false
	}
	k, v, ok := strings.Cut(s, ":")
	return yamlScalar(k), strings.TrimSpace(v), ok
}

// YAML edits operate on indentation blocks, leaving other blocks and comments intact.
// shortcut: flow-style maps and anchors are refused for edited blocks; use block-style XcodeGen YAML.
func block(lines []string, start int) int {
	n := indent(lines[start])
	for i := start + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "" && !strings.HasPrefix(strings.TrimSpace(lines[i]), "#") && indent(lines[i]) <= n {
			return i
		}
	}
	return len(lines)
}
func child(lines []string, start, end int, key string) (int, int, error) {
	base := -1
	for i := start; i < end; i++ {
		k, v, ok := yamlKey(lines[i])
		if !ok {
			continue
		}
		n := indent(lines[i])
		if base < 0 {
			base = n
		}
		if n == base && k == key {
			if v != "" && !strings.HasPrefix(v, "#") {
				return 0, 0, fmt.Errorf("%s requires a block-style YAML mapping", key)
			}
			return i, block(lines, i), nil
		}
	}
	return -1, -1, nil
}
func projectLines(dir string) ([]string, error) {
	b, e := os.ReadFile(filepath.Join(dir, "project.yml"))
	if e != nil {
		return nil, e
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"), nil
}
func saveProject(dir string, lines []string) error {
	return config.Atomic(filepath.Join(dir, "project.yml"), []byte(strings.Join(lines, "\n")+"\n"))
}
func splice(lines []string, start, end int, insert []string) []string {
	out := append([]string{}, lines[:start]...)
	out = append(out, insert...)
	return append(out, lines[end:]...)
}
func packageBlocks(lines []string) (int, int, error) { return child(lines, 0, len(lines), "packages") }
func ListSPMPackages(dir string) ([]SPMPackage, error) {
	if manifest, ok, err := swiftPMManifest(dir); err != nil {
		return nil, err
	} else if ok {
		return listSwiftPMPackages(manifest)
	}
	lines, e := projectLines(dir)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	s, end, e := packageBlocks(lines)
	if e != nil || s < 0 {
		return nil, e
	}
	out := []SPMPackage{}
	for i := s + 1; i < end; {
		k, v, ok := yamlKey(lines[i])
		if !ok {
			i++
			continue
		}
		if indent(lines[i]) != indent(lines[s])+2 {
			return nil, fmt.Errorf("unsupported package indentation")
		}
		if v != "" && !strings.HasPrefix(v, "#") {
			return nil, fmt.Errorf("package %s requires block mapping", k)
		}
		stop := block(lines, i)
		p := SPMPackage{Name: k}
		for j := i + 1; j < stop; j++ {
			key, v, ok := yamlKey(lines[j])
			if !ok {
				continue
			}
			switch key {
			case "url":
				p.URL = yamlScalar(v)
			case "from", "exactVersion", "branch", "revision":
				p.Requirement = key + ":" + yamlScalar(v)
			}
		}
		p.Product = packageProduct(lines, k)
		out = append(out, p)
		i = stop
	}
	return out, nil
}
func packageProduct(lines []string, name string) string {
	for i, l := range lines {
		if strings.TrimSpace(l) == "- package: "+yamlQuote(name) || strings.TrimSpace(l) == "- package: "+name {
			if i+1 < len(lines) {
				k, v, _ := yamlKey(lines[i+1])
				if k == "product" {
					return yamlScalar(v)
				}
			}
		}
	}
	return ""
}
func validatePackage(p SPMPackage) error {
	if !packageName.MatchString(p.Name) {
		return fmt.Errorf("invalid package name")
	}
	u, e := url.Parse(p.URL)
	if !(e == nil && (u.Scheme == "https" || u.Scheme == "ssh") && u.Host != "" && u.Path != "" && !strings.ContainsAny(p.URL, " \t\r\n")) {
		if !regexp.MustCompile(`^[A-Za-z0-9_.-]+@[A-Za-z0-9.-]+:[A-Za-z0-9_./-]+$`).MatchString(p.URL) {
			return fmt.Errorf("package URL must use HTTPS or SSH")
		}
	}
	if p.Requirement == "" {
		return fmt.Errorf("package requirement is required")
	}
	return nil
}
func appTarget(lines []string) (int, int, error) {
	s, end, e := child(lines, 0, len(lines), "targets")
	if e != nil {
		return 0, 0, e
	}
	if s < 0 {
		return 0, 0, fmt.Errorf("project has no targets")
	}
	for i := s + 1; i < end; i++ {
		if indent(lines[i]) != indent(lines[s])+2 {
			continue
		}
		_, v, ok := yamlKey(lines[i])
		if !ok {
			continue
		}
		if v != "" {
			return 0, 0, fmt.Errorf("target requires block mapping")
		}
		stop := block(lines, i)
		for j := i + 1; j < stop; j++ {
			k, v, _ := yamlKey(lines[j])
			if k == "type" && yamlScalar(v) == "application" {
				return i, stop, nil
			}
		}
	}
	return 0, 0, fmt.Errorf("no application target")
}
func validateDependencies(lines []string) error {
	for i, l := range lines {
		k, v, ok := yamlKey(l)
		if !ok || k != "dependencies" {
			continue
		}
		if v != "" && !strings.HasPrefix(v, "#") {
			return fmt.Errorf("dependencies require a block-style YAML list")
		}
		for j := i + 1; j < block(lines, i); j++ {
			s := strings.TrimSpace(lines[j])
			if strings.HasPrefix(s, "- {") || strings.HasPrefix(s, "- *") {
				return fmt.Errorf("dependency entries require block-style YAML mappings")
			}
		}
	}
	return nil
}
func addDependency(lines []string, kind, name, product string) ([]string, error) {
	s, end, e := appTarget(lines)
	if e != nil {
		return nil, e
	}
	ds, de, e := child(lines, s+1, end, "dependencies")
	if e != nil {
		return nil, e
	}
	n := indent(lines[s]) + 2
	var insert []string
	if ds < 0 {
		ds = end
		de = end
		insert = append(insert, strings.Repeat(" ", n)+"dependencies:")
	} else {
		n = indent(lines[ds])
		ds = de
	}
	insert = append(insert, strings.Repeat(" ", n+2)+"- "+kind+": "+yamlQuote(name))
	if product != "" {
		insert = append(insert, strings.Repeat(" ", n+4)+"product: "+yamlQuote(product))
	}
	return splice(lines, ds, ds, insert), nil
}
func removeDependency(lines []string, kind, name string) []string {
	for i := 0; i < len(lines); i++ {
		k, v, ok := yamlKey(strings.TrimSpace(lines[i]))
		if ok && k == "- "+kind && yamlScalar(v) == name {
			end := block(lines, i)
			lines = splice(lines, i, end, nil)
			i--
		}
	}
	return lines
}
func AddSPMPackage(dir string, p SPMPackage) error {
	if e := validatePackage(p); e != nil {
		return e
	}
	if manifest, ok, err := swiftPMManifest(dir); err != nil {
		return err
	} else if ok {
		return addSwiftPMPackage(manifest, p)
	}
	lines, e := projectLines(dir)
	if e != nil {
		return e
	}
	if e = validateDependencies(lines); e != nil {
		return e
	}
	s, end, e := packageBlocks(lines)
	if e != nil {
		return e
	}
	if s < 0 {
		lines = append(lines, "packages:")
		s = len(lines) - 1
		end = len(lines)
	}
	for i := s + 1; i < end; i++ {
		k, _, ok := yamlKey(lines[i])
		if ok && k == p.Name && indent(lines[i]) == 2 {
			stop := block(lines, i)
			lines = splice(lines, i, stop, nil)
			break
		}
	}
	s, end, e = packageBlocks(lines)
	if e != nil {
		return e
	}
	kind, req, ok := strings.Cut(p.Requirement, ":")
	if !ok {
		kind = "from"
		req = p.Requirement
	}
	switch kind {
	case "from", "exactVersion", "branch", "revision":
	default:
		return fmt.Errorf("unsupported package requirement %q", kind)
	}
	if strings.TrimSpace(req) == "" {
		return fmt.Errorf("empty requirement")
	}
	lines = splice(lines, end, end, []string{"  " + p.Name + ":", "    url: " + yamlQuote(p.URL), "    " + kind + ": " + yamlQuote(req)})
	lines = removeDependency(lines, "package", p.Name)
	lines, e = addDependency(lines, "package", p.Name, p.Product)
	if e != nil {
		return e
	}
	return saveProject(dir, lines)
}
func RemoveSPMPackage(dir, name string) error {
	if !packageName.MatchString(name) {
		return fmt.Errorf("invalid package name")
	}
	if manifest, ok, err := swiftPMManifest(dir); err != nil {
		return err
	} else if ok {
		return removeSwiftPMPackage(manifest, name)
	}
	lines, e := projectLines(dir)
	if e != nil {
		return e
	}
	if e = validateDependencies(lines); e != nil {
		return e
	}
	s, end, e := packageBlocks(lines)
	if e != nil {
		return e
	}
	if s >= 0 {
		for i := s + 1; i < end; i++ {
			k, _, ok := yamlKey(lines[i])
			if ok && k == name && indent(lines[i]) == indent(lines[s])+2 {
				lines = splice(lines, i, block(lines, i), nil)
				break
			}
		}
	}
	return saveProject(dir, removeDependency(lines, "package", name))
}

// settingLines selects project and application settings, excluding test targets.
func settingLines(lines []string) ([]int, error) {
	indices := []int{}
	scopes := [][2]int{{0, len(lines)}}
	app, end, e := appTarget(lines)
	if e == nil {
		scopes = append(scopes, [2]int{app + 1, end})
	} else {
		target, _, err := child(lines, 0, len(lines), "targets")
		if err != nil {
			return nil, err
		}
		if target >= 0 {
			return nil, e
		}
	}
	for _, scope := range scopes {
		s, end, e := child(lines, scope[0], scope[1], "settings")
		if e != nil {
			return nil, e
		}
		if s < 0 {
			continue
		}
		base, baseEnd, e := child(lines, s+1, end, "base")
		if e != nil {
			return nil, e
		}
		start := s + 1
		level := indent(lines[s]) + 2
		if base >= 0 {
			start = base + 1
			end = baseEnd
			level = indent(lines[base]) + 2
		}
		for i := start; i < end; i++ {
			k, _, ok := yamlKey(lines[i])
			if ok && indent(lines[i]) == level && validAssignment(k, "") {
				indices = append(indices, i)
			}
		}
	}
	return indices, nil
}
func mergeYAMLSettings(lines []string, settings map[string]string) error {
	indices, e := settingLines(lines)
	if e != nil {
		return e
	}
	for _, i := range indices {
		k, v, _ := yamlKey(lines[i])
		settings[k] = yamlScalar(v)
	}
	return nil
}
