package projectext

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"blackburn/internal/config"
)

type AssetEntry struct{ Name, Kind, Path string }

func safeName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00\r\n") {
		return fmt.Errorf("invalid resource name")
	}
	return nil
}
func assetsDir(dir string) (string, error) {
	root := rootDir(dir)
	found := []string{}
	e := filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			if skipDir(d.Name()) {
				return filepath.SkipDir
			}
			if d.Name() == "Assets.xcassets" {
				found = append(found, p)
				return filepath.SkipDir
			}
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	if len(found) > 1 {
		return "", fmt.Errorf("multiple Assets.xcassets catalogs")
	}
	if len(found) == 1 {
		return found[0], nil
	}
	return filepath.Join(root, "Resources", "Assets.xcassets"), nil
}
func colorComponents(s string) (map[string]string, error) {
	if !strings.HasPrefix(s, "#") || (len(s) != 7 && len(s) != 9) {
		return nil, fmt.Errorf("color must be #RRGGBB or #RRGGBBAA")
	}
	b, e := hex.DecodeString(s[1:])
	if e != nil {
		return nil, e
	}
	if len(b) == 3 {
		b = append(b, 255)
	}
	out := map[string]string{}
	for i, k := range []string{"red", "green", "blue", "alpha"} {
		out[k] = strconv.FormatFloat(float64(b[i])/255, 'f', 6, 64)
	}
	return out, nil
}
func AddColorSet(dir, name, lightHex, darkHex string) (string, error) {
	if e := safeName(name); e != nil {
		return "", e
	}
	light, e := colorComponents(lightHex)
	if e != nil {
		return "", e
	}
	dark, e := colorComponents(darkHex)
	if e != nil {
		return "", e
	}
	assets, e := assetsDir(dir)
	if e != nil {
		return "", e
	}
	colors := []any{map[string]any{"idiom": "universal", "color": map[string]any{"color-space": "srgb", "components": light}}, map[string]any{"idiom": "universal", "appearances": []any{map[string]string{"appearance": "luminosity", "value": "dark"}}, "color": map[string]any{"color-space": "srgb", "components": dark}}}
	path := filepath.Join(assets, name+".colorset", "Contents.json")
	return path, writeJSON(path, map[string]any{"colors": colors, "info": map[string]any{"author": "xcode", "version": 1}})
}
func AddImageSet(dir, name string, scales map[string]string, preserveVector bool) (string, error) {
	if e := safeName(name); e != nil {
		return "", e
	}
	if len(scales) == 0 {
		return "", fmt.Errorf("at least one image is required")
	}
	if _, ok := scales["universal"]; ok && len(scales) > 1 {
		return "", fmt.Errorf("universal image cannot be combined with scale variants")
	}
	keys := []string{}
	for k := range scales {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	files := map[string][]byte{}
	images := []any{}
	for _, k := range keys {
		switch k {
		case "1x", "2x", "3x", "universal":
		default:
			return "", fmt.Errorf("invalid image scale %q", k)
		}
		src := scales[k]
		ext := strings.ToLower(filepath.Ext(src))
		switch ext {
		case ".png", ".jpg", ".pdf", ".svg":
		default:
			return "", fmt.Errorf("unsupported image file %s", src)
		}
		b, e := os.ReadFile(src)
		if e != nil {
			return "", e
		}
		filename := k + ext
		files[filename] = b
		entry := map[string]string{"idiom": "universal", "filename": filename}
		if k != "universal" {
			entry["scale"] = k
		}
		images = append(images, entry)
	}
	assets, e := assetsDir(dir)
	if e != nil {
		return "", e
	}
	dst := filepath.Join(assets, name+".imageset")
	for _, k := range keys {
		filename := k + strings.ToLower(filepath.Ext(scales[k]))
		if e = config.Atomic(filepath.Join(dst, filename), files[filename]); e != nil {
			return "", e
		}
	}
	value := map[string]any{"images": images, "info": map[string]any{"author": "xcode", "version": 1}}
	if preserveVector {
		value["properties"] = map[string]bool{"preserves-vector-representation": true}
	}
	path := filepath.Join(dst, "Contents.json")
	return path, writeJSON(path, value)
}
func ListAssets(dir string) ([]AssetEntry, error) {
	assets, e := assetsDir(dir)
	if e != nil {
		return nil, e
	}
	entries, e := os.ReadDir(assets)
	if os.IsNotExist(e) {
		return []AssetEntry{}, nil
	}
	if e != nil {
		return nil, e
	}
	out := []AssetEntry{}
	for _, d := range entries {
		ext := filepath.Ext(d.Name())
		if d.IsDir() && (ext == ".colorset" || ext == ".imageset" || ext == ".appiconset") {
			out = append(out, AssetEntry{Name: strings.TrimSuffix(d.Name(), ext), Kind: strings.TrimPrefix(ext, "."), Path: filepath.Join(assets, d.Name())})
		}
	}
	return out, nil
}
