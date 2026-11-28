package xcodefree

import (
	"blackburn/internal/config"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type XcconfigFile struct {
	Lines    []string
	Settings map[string]string
}

var assignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*(?:\[[^\]]+\])*)\s*=\s*(.*)$`)

func validAssignment(k, v string) bool {
	m := assignment.FindStringSubmatch(k + " = x")
	return m != nil && m[1] == k && !strings.ContainsAny(k+v, "\r\n")
}

// Mask comments without changing byte offsets so updates retain their original text.
func xcconfigCode(line string, inBlock *bool) string {
	b := []byte(line)
	quoted := false
	escaped := false
	for i := 0; i < len(b); i++ {
		if *inBlock {
			if i+1 < len(b) && line[i:i+2] == "*/" {
				b[i] = ' '
				b[i+1] = ' '
				i++
				*inBlock = false
			} else {
				b[i] = ' '
			}
			continue
		}
		if escaped {
			escaped = false
			continue
		}
		if quoted && b[i] == '\\' {
			escaped = true
			continue
		}
		if b[i] == '"' {
			quoted = !quoted
			continue
		}
		if quoted {
			continue
		}
		if i+1 < len(b) && line[i:i+2] == "//" {
			for j := i; j < len(b); j++ {
				b[j] = ' '
			}
			break
		}
		if i+1 < len(b) && line[i:i+2] == "/*" {
			*inBlock = true
			b[i] = ' '
			b[i+1] = ' '
			i++
		}
	}
	return string(b)
}
func xcconfigAssignment(line string, inBlock *bool) (key, value string, start, end int) {
	code := xcconfigCode(line, inBlock)
	trim := strings.TrimSpace(code)
	m := assignment.FindStringSubmatch(trim)
	if m == nil {
		return "", "", 0, 0
	}
	key = m[1]
	value = strings.TrimSpace(m[2])
	offset := len(code) - len(strings.TrimLeft(code, " \t"))
	eq := offset + len(key)
	eq += strings.Index(code[eq:], "=")
	start = eq + 1
	for start < len(code) && (code[start] == ' ' || code[start] == '\t') {
		start++
	}
	end = len(strings.TrimRight(code, " \t"))
	if end < start {
		start = eq + 1
		for start < len(line) && (line[start] == ' ' || line[start] == '\t') {
			start++
		}
		end = start
	}
	return
}
func ReadXcconfig(path string) (XcconfigFile, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return XcconfigFile{}, e
	}
	f := XcconfigFile{Lines: strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"), Settings: map[string]string{}}
	inBlock := false
	for _, line := range f.Lines {
		k, v, _, _ := xcconfigAssignment(line, &inBlock)
		if k != "" {
			f.Settings[k] = v
		}
	}
	return f, nil
}
func UpsertXcconfig(path string, updates map[string]string) error {
	for k, v := range updates {
		if !validAssignment(k, v) {
			return fmt.Errorf("invalid xcconfig assignment %q", k)
		}
	}
	f, e := ReadXcconfig(path)
	if os.IsNotExist(e) {
		f = XcconfigFile{}
	} else if e != nil {
		return e
	}
	seen := map[string]bool{}
	inBlock := false
	for i, l := range f.Lines {
		k, _, start, end := xcconfigAssignment(l, &inBlock)
		if k == "" {
			continue
		}
		if v, ok := updates[k]; ok {
			suffix := l[end:]
			if end == start && strings.TrimSpace(suffix) != "" {
				suffix = " " + suffix
			}
			f.Lines[i] = l[:start] + v + suffix
			seen[k] = true
		}
	}

	keys := []string{}
	for k := range updates {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		f.Lines = append(f.Lines, k+" = "+updates[k])
	}
	return config.Atomic(path, []byte(strings.Join(f.Lines, "\n")+"\n"))
}
func ParseAllXcconfigDir(dir string) (map[string]string, error) {
	paths, e := filepath.Glob(filepath.Join(dir, "*.xcconfig"))
	if e != nil {
		return nil, e
	}
	out := map[string]string{}
	for _, p := range paths {
		f, e := ReadXcconfig(p)
		if e != nil {
			return nil, e
		}
		for k, v := range f.Settings {
			out[k] = v
		}
	}
	return out, nil
}
