package nativedx

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

//go:embed hotreload_assets/BlackburnSimStream.swift hotreload_assets/blackburn_fishhook.h hotreload_assets/blackburn_fishhook.c hotreload_assets/BlackburnHotReloadRuntime.swift hotreload_assets/blackburn-hotreload.py
var hotReloadAssets embed.FS

func EmbeddedAssets() map[string][]byte {
	result := map[string][]byte{}
	entries, _ := hotReloadAssets.ReadDir("hotreload_assets")
	for _, e := range entries {
		b, _ := hotReloadAssets.ReadFile("hotreload_assets/" + e.Name())
		result[e.Name()] = b
	}
	return result
}
func AssetsVersion() string {
	h := sha256.New()
	assets := EmbeddedAssets()
	keys := make([]string, 0, len(assets))
	for k := range assets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "%s\x00", k)
		h.Write(assets[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}
func XcodegenFingerprint(dir string, snap map[string]FileStamp) (string, error) {
	h := sha256.New()
	keys := make([]string, 0, len(snap))
	for k := range snap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "%s\x00", k)
	}
	configs, err := filepath.Glob(filepath.Join(dir, "Config", "*.xcconfig"))
	if err != nil {
		return "", err
	}
	paths := append([]string{filepath.Join(dir, "project.yml")}, configs...)
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if os.IsNotExist(err) && p == filepath.Join(dir, "project.yml") {
			continue
		}
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00", filepath.Base(p))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type HotReloadResult struct {
	OK                 bool    `json:"ok"`
	Cached             bool    `json:"cached"`
	Dylib              string  `json:"dylib"`
	Seq                int     `json:"seq"`
	ReboundSymbols     int     `json:"rebound_symbols"`
	PatchedObjCClasses int     `json:"patched_objc_classes"`
	CompileError       bool    `json:"compile_error"`
	FallbackReason     string  `json:"fallback_reason"`
	Error              string  `json:"error"`
	CompileMs          float64 `json:"compile_ms"`
	LinkMs             float64 `json:"link_ms"`
	InjectMs           float64 `json:"inject_ms"`
	FilesIndexed       int     `json:"files_indexed"`
}

var typeDecl = regexp.MustCompile(`\b(struct|class|enum|actor|protocol|extension)\s+[A-Za-z_]`)
var signatureDecl = regexp.MustCompile(`\b(func\s+|init\s*\(|subscript\s*\()`)
var wrapperDecl = regexp.MustCompile(`@(State|Binding|StateObject|ObservedObject|Environment|EnvironmentObject|AppStorage|FocusState|Published|Query|Bindable)\b`)

// swiftLines removes comments and replaces literals with stable tokens so braces and
// declaration-like text inside Swift strings cannot affect structural checks.
func swiftLines(source string) []string {
	var out strings.Builder
	for i := 0; i < len(source); {
		if strings.HasPrefix(source[i:], "//") {
			for i < len(source) && source[i] != '\n' {
				i++
			}
			continue
		}
		if strings.HasPrefix(source[i:], "/*") {
			depth := 1
			i += 2
			for i < len(source) && depth > 0 {
				if strings.HasPrefix(source[i:], "/*") {
					depth++
					i += 2
				} else if strings.HasPrefix(source[i:], "*/") {
					depth--
					i += 2
				} else {
					if source[i] == '\n' {
						out.WriteByte('\n')
					}
					i++
				}
			}
			if depth > 0 {
				out.WriteString("__unclosed_literal__")
			}
			out.WriteByte(' ')
			continue
		}
		start := i
		hashes := 0
		for i+hashes < len(source) && source[i+hashes] == '#' {
			hashes++
		}
		q := i + hashes
		if q < len(source) && source[q] == '"' {
			delimiter := "\""
			if strings.HasPrefix(source[q:], "\"\"\"") {
				delimiter = "\"\"\""
			}
			close := delimiter + strings.Repeat("#", hashes)
			i = q + len(delimiter)
			ended := false
			for i < len(source) {
				if strings.HasPrefix(source[i:], close) {
					i += len(close)
					ended = true
					break
				}
				if source[i] == '\\' {
					escape := "\\" + strings.Repeat("#", hashes)
					if strings.HasPrefix(source[i:], escape) && i+len(escape) < len(source) {
						i += len(escape) + 1
						continue
					}
				}
				i++
			}
			sum := sha256.Sum256([]byte(source[start:i]))
			fmt.Fprintf(&out, "__literal_%x", sum[:])
			if !ended {
				out.WriteString("__unclosed_literal__")
			}
			continue
		}
		out.WriteByte(source[i])
		i++
	}
	return strings.Split(out.String(), "\n")
}

// Structural declarations must remain identical; executable body changes are eligible.
func swiftStructure(source string) (map[string][]string, bool) {
	result := map[string][]string{}
	clean := strings.Join(swiftLines(source), "\n")
	depth := 0
	typeBodies := map[int]bool{}
	pending := ""
	var segment strings.Builder
	consume := func(delimiter rune) {
		t := strings.TrimSpace(segment.String())
		segment.Reset()
		reason := pending
		if t != "" {
			if strings.Contains(t, "@main") {
				result["entrypoint_changed"] = append(result["entrypoint_changed"], "@main")
				t = strings.TrimSpace(strings.ReplaceAll(t, "@main", ""))
			}
			if reason == "" {
				switch {
				case regexp.MustCompile(`\bimport\s`).MatchString(t):
					reason = "import_changed"
				case signatureDecl.MatchString(t):
					reason = "signature_changed"
				case typeDecl.MatchString(t):
					reason = "type_declaration_changed"
				case wrapperDecl.MatchString(t):
					reason = "stored_property_changed"
				case typeBodies[depth] && t != "":
					reason = "stored_property_changed"
				}
			}
			if reason != "" && t != "" {
				result[reason] = append(result[reason], strings.Join(strings.Fields(t), " "))
			}
		}
		if delimiter == '{' {
			depth++
			if reason == "type_declaration_changed" {
				typeBodies[depth] = true
			}
			pending = ""
		} else if delimiter == '}' {
			delete(typeBodies, depth)
			depth--
			pending = ""
		} else if reason == "signature_changed" || reason == "type_declaration_changed" {
			pending = reason
		} else {
			pending = ""
		}
	}
	for _, c := range clean {
		switch c {
		case '{', '}', '\n', ';':
			consume(c)
		default:
			segment.WriteRune(c)
		}
	}
	consume(0)
	return result, depth == 0 && pending == "" && !strings.Contains(clean, "__unclosed_literal__")
}
func ClassifyHotReload(changed []string, prevFiles, currFiles map[string]string) (bool, string) {
	if len(changed) == 0 {
		return false, "non_swift_change"
	}
	for _, f := range changed {
		if filepath.Ext(f) != ".swift" {
			return false, "non_swift_change"
		}
	}
	for _, f := range changed {
		prev, p := prevFiles[f]
		curr, c := currFiles[f]
		if !p || !c {
			return false, "file_added_or_removed"
		}
		a, validA := swiftStructure(prev)
		b, validB := swiftStructure(curr)
		for _, reason := range []string{"entrypoint_changed", "import_changed", "type_declaration_changed", "stored_property_changed", "signature_changed"} {
			if strings.Join(a[reason], "\n") != strings.Join(b[reason], "\n") {
				return false, reason
			}
		}
		if !validA || !validB {
			return false, "signature_changed"
		}
	}
	return true, ""
}
