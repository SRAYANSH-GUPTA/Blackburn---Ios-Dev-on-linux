package xcodefree

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"blackburn/internal/config"
)

var (
	swiftPackageCallRe = regexp.MustCompile(`\.package\s*\(`)
	swiftURLArgRe      = regexp.MustCompile(`\burl\s*:\s*"([^"]+)"`)
	swiftReqArgRe      = regexp.MustCompile(`\b(from|exact|branch|revision)\s*:\s*"([^"]+)"`)
	swiftProductArgRe  = regexp.MustCompile(`\.product\s*\(\s*name\s*:\s*"([^"]+)"\s*,\s*package\s*:\s*"([^"]+)"\s*\)`)
	swiftTargetCallRe  = regexp.MustCompile(`\.(?:executableTarget|target)\s*\(`)
)

func swiftPMManifest(dir string) (string, bool, error) {
	if _, err := os.Stat(filepath.Join(dir, "project.yml")); err == nil {
		return "", false, nil
	}
	if st, err := os.Stat(filepath.Join(dir, "Package.swift")); err == nil && st.Mode().IsRegular() {
		return filepath.Join(dir, "Package.swift"), true, nil
	}
	root, err := discoverProjectRoot(dir)
	if err != nil {
		return "", false, err
	}
	if isSwiftPM(root) {
		return filepath.Join(root, "Package.swift"), true, nil
	}
	return "", false, nil
}

func packageIdentity(rawURL, fallback string) string {
	s := strings.TrimSpace(rawURL)
	s = strings.TrimRight(s, "/")
	if i := strings.LastIndexAny(s, "/:"); i >= 0 && i+1 < len(s) {
		s = s[i+1:]
	}
	s = strings.TrimSuffix(s, ".git")
	if s != "" {
		return s
	}
	return fallback
}

func parseSwiftRequirement(req string) (string, string, error) {
	kind, val, ok := strings.Cut(req, ":")
	if !ok {
		kind = "from"
		val = req
	}
	switch kind {
	case "from", "exact", "branch", "revision":
	case "exactVersion":
		kind = "exact"
	default:
		return "", "", fmt.Errorf("unsupported package requirement %q", kind)
	}
	val = strings.TrimSpace(val)
	if val == "" {
		return "", "", fmt.Errorf("empty requirement")
	}
	return kind, val, nil
}

func skipSwiftString(src string, i int) int {
	for j := i + 1; j < len(src); j++ {
		if src[j] == '\\' {
			j++
			continue
		}
		if src[j] == '"' {
			return j
		}
	}
	return len(src) - 1
}

func skipSwiftComment(src string, i int) (int, bool) {
	if i+1 >= len(src) || src[i] != '/' {
		return i, false
	}
	if src[i+1] == '/' {
		j := i + 2
		for j < len(src) && src[j] != '\n' {
			j++
		}
		return j, true
	}
	if src[i+1] == '*' {
		depth := 1
		j := i + 2
		for j+1 < len(src) && depth > 0 {
			if src[j] == '/' && src[j+1] == '*' {
				depth++
				j += 2
				continue
			}
			if src[j] == '*' && src[j+1] == '/' {
				depth--
				j += 2
				continue
			}
			j++
		}
		return j - 1, true
	}
	return i, false
}

func findMatchingDelim(src string, openIdx int, open, close byte) int {
	depth := 0
	for i := openIdx; i < len(src); i++ {
		if src[i] == '"' {
			i = skipSwiftString(src, i)
			continue
		}
		if next, ok := skipSwiftComment(src, i); ok {
			i = next
			continue
		}
		if src[i] == open {
			depth++
		} else if src[i] == close {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func splitTopLevel(src string) []string {
	var parts []string
	start := 0
	parens, brackets, braces := 0, 0, 0
	for i := 0; i < len(src); i++ {
		if src[i] == '"' {
			i = skipSwiftString(src, i)
			continue
		}
		if next, ok := skipSwiftComment(src, i); ok {
			i = next
			continue
		}
		switch src[i] {
		case '(':
			parens++
		case ')':
			if parens > 0 {
				parens--
			}
		case '[':
			brackets++
		case ']':
			if brackets > 0 {
				brackets--
			}
		case '{':
			braces++
		case '}':
			if braces > 0 {
				braces--
			}
		case ',':
			if parens == 0 && brackets == 0 && braces == 0 {
				if item := strings.TrimSpace(src[start:i]); item != "" {
					parts = append(parts, item)
				}
				start = i + 1
			}
		}
	}
	if item := strings.TrimSpace(src[start:]); item != "" {
		parts = append(parts, item)
	}
	return parts
}

func isIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// findNamedArg finds a depth-0 Swift argument label "<name>:" within src[start:end].
func findNamedArg(src string, start, end int, name string) (int, int, bool) {
	parens, brackets, braces := 0, 0, 0
	for i := start; i < end; i++ {
		if src[i] == '"' {
			i = skipSwiftString(src, i)
			continue
		}
		if next, ok := skipSwiftComment(src, i); ok {
			i = next
			continue
		}
		switch src[i] {
		case '(':
			parens++
		case ')':
			if parens > 0 {
				parens--
			}
		case '[':
			brackets++
		case ']':
			if brackets > 0 {
				brackets--
			}
		case '{':
			braces++
		case '}':
			if braces > 0 {
				braces--
			}
		default:
			if parens == 0 && brackets == 0 && braces == 0 && strings.HasPrefix(src[i:], name) {
				if i > start && isIdentChar(src[i-1]) {
					continue
				}
				j := i + len(name)
				for j < end && (src[j] == ' ' || src[j] == '\t') {
					j++
				}
				if j < end && src[j] == ':' {
					return i, j + 1, true
				}
			}
		}
	}
	return -1, -1, false
}

func findPackageCall(src string) (int, int, error) {
	re := regexp.MustCompile(`\bPackage\s*\(`)
	loc := re.FindStringIndex(src)
	if loc == nil {
		return -1, -1, fmt.Errorf("Package.swift has no Package(...) declaration")
	}
	open := loc[1] - 1
	close := findMatchingDelim(src, open, '(', ')')
	if close < 0 {
		return -1, -1, fmt.Errorf("Package.swift has unterminated Package(...)")
	}
	return open, close, nil
}

func findArrayBounds(src string, afterColon, limit int) (int, int, error) {
	i := afterColon
	for i < limit && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
		i++
	}
	if i >= limit || src[i] != '[' {
		return -1, -1, fmt.Errorf("expected '[' for Swift array")
	}
	close := findMatchingDelim(src, i, '[', ']')
	if close < 0 || close > limit {
		return -1, -1, fmt.Errorf("unterminated Swift array")
	}
	return i, close, nil
}

func lineIndentAt(src string, pos int) string {
	lineStart := strings.LastIndex(src[:pos], "\n") + 1
	i := lineStart
	for i < pos && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	return src[lineStart:i]
}

func formatSwiftArray(items []string, baseIndent string) string {
	if len(items) == 0 {
		return "[]"
	}
	itemIndent := baseIndent + "    "
	var b strings.Builder
	b.WriteString("[\n")
	for i, item := range items {
		b.WriteString(itemIndent)
		b.WriteString(strings.TrimSpace(item))
		if i+1 < len(items) {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString(baseIndent)
	b.WriteString("]")
	return b.String()
}

func parseSwiftPackageEntry(item string) (SPMPackage, bool) {
	if !swiftPackageCallRe.MatchString(item) {
		return SPMPackage{}, false
	}
	um := swiftURLArgRe.FindStringSubmatch(item)
	if len(um) < 2 {
		return SPMPackage{}, false
	}
	p := SPMPackage{
		Name: packageIdentity(um[1], ""),
		URL:  um[1],
	}
	if rm := swiftReqArgRe.FindStringSubmatch(item); len(rm) == 3 {
		p.Requirement = rm[1] + ":" + rm[2]
	}
	return p, true
}

func findAppTargetCall(src string, pkgOpen, pkgClose int) (int, int, bool) {
	_, tColon, ok := findNamedArg(src, pkgOpen+1, pkgClose, "targets")
	if !ok {
		return -1, -1, false
	}
	arrOpen, arrClose, err := findArrayBounds(src, tColon, pkgClose)
	if err != nil {
		return -1, -1, false
	}
	loc := swiftTargetCallRe.FindStringIndex(src[arrOpen+1 : arrClose])
	if loc == nil {
		return -1, -1, false
	}
	open := arrOpen + 1 + loc[1] - 1
	close := findMatchingDelim(src, open, '(', ')')
	if close < 0 || close > arrClose {
		return -1, -1, false
	}
	return open, close, true
}

func listSwiftPMPackages(manifest string) ([]SPMPackage, error) {
	b, err := os.ReadFile(manifest)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	src := string(b)
	pkgOpen, pkgClose, err := findPackageCall(src)
	if err != nil {
		return nil, err
	}
	products := map[string]string{}
	if tOpen, tClose, ok := findAppTargetCall(src, pkgOpen, pkgClose); ok {
		if _, dColon, ok := findNamedArg(src, tOpen+1, tClose, "dependencies"); ok {
			if aOpen, aClose, err := findArrayBounds(src, dColon, tClose); err == nil {
				for _, item := range splitTopLevel(src[aOpen+1 : aClose]) {
					if m := swiftProductArgRe.FindStringSubmatch(item); len(m) == 3 {
						products[strings.ToLower(m[2])] = m[1]
					}
				}
			}
		}
	}
	_, dColon, ok := findNamedArg(src, pkgOpen+1, pkgClose, "dependencies")
	if !ok {
		return nil, nil
	}
	aOpen, aClose, err := findArrayBounds(src, dColon, pkgClose)
	if err != nil {
		return nil, err
	}
	var out []SPMPackage
	for _, item := range splitTopLevel(src[aOpen+1 : aClose]) {
		p, ok := parseSwiftPackageEntry(item)
		if !ok {
			continue
		}
		if prod, ok := products[strings.ToLower(p.Name)]; ok {
			p.Product = prod
		}
		out = append(out, p)
	}
	return out, nil
}

func addSwiftPMPackage(manifest string, p SPMPackage) error {
	reqKind, reqVal, err := parseSwiftRequirement(p.Requirement)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(manifest)
	if err != nil {
		return err
	}
	src := string(b)
	identity := packageIdentity(p.URL, p.Name)
	product := strings.TrimSpace(p.Product)
	if product == "" {
		product = p.Name
	}
	pkgEntry := fmt.Sprintf(".package(url: %s, %s: %s)", yamlQuote(p.URL), reqKind, yamlQuote(reqVal))
	prodEntry := fmt.Sprintf(".product(name: %s, package: %s)", yamlQuote(product), yamlQuote(identity))

	// 1. Update or insert Package(..., dependencies: [...])
	pkgOpen, pkgClose, err := findPackageCall(src)
	if err != nil {
		return err
	}
	if dStart, dColon, ok := findNamedArg(src, pkgOpen+1, pkgClose, "dependencies"); ok {
		aOpen, aClose, err := findArrayBounds(src, dColon, pkgClose)
		if err != nil {
			return err
		}
		items := splitTopLevel(src[aOpen+1 : aClose])
		kept := make([]string, 0, len(items)+1)
		for _, item := range items {
			if existing, ok := parseSwiftPackageEntry(item); ok && (strings.EqualFold(existing.Name, identity) || strings.EqualFold(existing.Name, p.Name) || existing.URL == p.URL) {
				continue
			}
			kept = append(kept, item)
		}
		kept = append(kept, pkgEntry)
		baseIndent := lineIndentAt(src, dStart)
		src = src[:aOpen] + formatSwiftArray(kept, baseIndent) + src[aClose+1:]
	} else {
		tStart, _, ok := findNamedArg(src, pkgOpen+1, pkgClose, "targets")
		if !ok {
			return fmt.Errorf("Package.swift has no targets")
		}
		baseIndent := lineIndentAt(src, tStart)
		lineStart := strings.LastIndex(src[:tStart], "\n") + 1
		block := baseIndent + "dependencies: " + formatSwiftArray([]string{pkgEntry}, baseIndent) + ",\n"
		src = src[:lineStart] + block + src[lineStart:]
	}

	// 2. Update or insert target dependencies: [...]
	pkgOpen, pkgClose, err = findPackageCall(src)
	if err != nil {
		return err
	}
	tOpen, tClose, ok := findAppTargetCall(src, pkgOpen, pkgClose)
	if !ok {
		return fmt.Errorf("Package.swift has no executableTarget or target")
	}
	if dStart, dColon, ok := findNamedArg(src, tOpen+1, tClose, "dependencies"); ok {
		aOpen, aClose, err := findArrayBounds(src, dColon, tClose)
		if err != nil {
			return err
		}
		items := splitTopLevel(src[aOpen+1 : aClose])
		kept := make([]string, 0, len(items)+1)
		for _, item := range items {
			if m := swiftProductArgRe.FindStringSubmatch(item); len(m) == 3 && (strings.EqualFold(m[2], identity) || strings.EqualFold(m[2], p.Name)) && strings.EqualFold(m[1], product) {
				continue
			}
			kept = append(kept, item)
		}
		kept = append(kept, prodEntry)
		baseIndent := lineIndentAt(src, dStart)
		src = src[:aOpen] + formatSwiftArray(kept, baseIndent) + src[aClose+1:]
	} else {
		nStart, _, ok := findNamedArg(src, tOpen+1, tClose, "name")
		if !ok {
			return fmt.Errorf("Package.swift target has no name argument")
		}
		baseIndent := lineIndentAt(src, nStart)
		// Find first argument after name: (e.g. path:, exclude:, sources:, resources:)
		insertAt := -1
		for _, arg := range []string{"path", "exclude", "sources", "resources", "publicHeadersPath", "cSettings", "cxxSettings", "swiftSettings", "linkerSettings", "plugins"} {
			if aStart, _, found := findNamedArg(src, tOpen+1, tClose, arg); found {
				if insertAt < 0 || aStart < insertAt {
					insertAt = aStart
				}
			}
		}
		if insertAt >= 0 {
			lineStart := strings.LastIndex(src[:insertAt], "\n") + 1
			block := baseIndent + "dependencies: " + formatSwiftArray([]string{prodEntry}, baseIndent) + ",\n"
			src = src[:lineStart] + block + src[lineStart:]
		} else {
			// Target only has name: "..."
			beforeClose := strings.TrimRight(src[:tClose], " \t\r\n")
			needsComma := !strings.HasSuffix(beforeClose, ",")
			prefix := beforeClose
			if needsComma {
				prefix += ","
			}
			block := "\n" + baseIndent + "dependencies: " + formatSwiftArray([]string{prodEntry}, baseIndent) + "\n" + lineIndentAt(src, tClose)
			src = prefix + block + src[tClose:]
		}
	}
	if !strings.HasSuffix(src, "\n") {
		src += "\n"
	}
	return config.Atomic(manifest, []byte(src))
}

func removeSwiftPMPackage(manifest, name string) error {
	b, err := os.ReadFile(manifest)
	if err != nil {
		return err
	}
	src := string(b)
	pkgOpen, pkgClose, err := findPackageCall(src)
	if err != nil {
		return err
	}
	removedIdentities := map[string]bool{strings.ToLower(name): true}
	if dStart, dColon, ok := findNamedArg(src, pkgOpen+1, pkgClose, "dependencies"); ok {
		aOpen, aClose, err := findArrayBounds(src, dColon, pkgClose)
		if err != nil {
			return err
		}
		items := splitTopLevel(src[aOpen+1 : aClose])
		kept := make([]string, 0, len(items))
		for _, item := range items {
			if existing, ok := parseSwiftPackageEntry(item); ok && strings.EqualFold(existing.Name, name) {
				removedIdentities[strings.ToLower(existing.Name)] = true
				continue
			}
			kept = append(kept, item)
		}
		baseIndent := lineIndentAt(src, dStart)
		src = src[:aOpen] + formatSwiftArray(kept, baseIndent) + src[aClose+1:]
	}
	pkgOpen, pkgClose, err = findPackageCall(src)
	if err != nil {
		return err
	}
	if tOpen, tClose, ok := findAppTargetCall(src, pkgOpen, pkgClose); ok {
		if dStart, dColon, ok := findNamedArg(src, tOpen+1, tClose, "dependencies"); ok {
			aOpen, aClose, err := findArrayBounds(src, dColon, tClose)
			if err != nil {
				return err
			}
			items := splitTopLevel(src[aOpen+1 : aClose])
			kept := make([]string, 0, len(items))
			for _, item := range items {
				if m := swiftProductArgRe.FindStringSubmatch(item); len(m) == 3 {
					if removedIdentities[strings.ToLower(m[2])] || strings.EqualFold(m[1], name) {
						continue
					}
				}
				if trimmed := strings.Trim(strings.TrimSpace(item), `"`); removedIdentities[strings.ToLower(trimmed)] {
					continue
				}
				kept = append(kept, item)
			}
			baseIndent := lineIndentAt(src, dStart)
			src = src[:aOpen] + formatSwiftArray(kept, baseIndent) + src[aClose+1:]
		}
	}
	if !strings.HasSuffix(src, "\n") {
		src += "\n"
	}
	return config.Atomic(manifest, []byte(src))
}
