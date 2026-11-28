package xcodefree

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"

	"blackburn/internal/config"
)

type IconResult struct {
	Path, ContentsPath  string
	HadAlpha, Flattened bool
}

func InstallAppIcon(dir, sourcePNG string, flattenAlpha bool) (IconResult, error) {
	f, e := os.Open(sourcePNG)
	if e != nil {
		return IconResult{}, e
	}
	defer f.Close()
	cfg, e := png.DecodeConfig(f)
	if e != nil {
		return IconResult{}, e
	}
	if cfg.Width != 1024 || cfg.Height != 1024 {
		return IconResult{}, fmt.Errorf("app icon must be 1024x1024")
	}
	if _, e = f.Seek(0, 0); e != nil {
		return IconResult{}, e
	}
	img, e := png.Decode(f)
	if e != nil {
		return IconResult{}, e
	}
	had := false
	for y := 0; y < 1024; y++ {
		for x := 0; x < 1024; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a < 65535 {
				had = true
			}
		}
	}
	if flattenAlpha {
		opaque := image.NewRGBA(img.Bounds())
		draw.Draw(opaque, opaque.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
		draw.Draw(opaque, opaque.Bounds(), img, img.Bounds().Min, draw.Over)
		img = opaque
	}
	root := projectRoot(dir)
	assets, e := filepath.Glob(filepath.Join(root, "Resources", "*.xcassets"))
	if e != nil {
		return IconResult{}, e
	}
	if len(assets) == 0 {
		e = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && filepath.Ext(p) == ".xcassets" {
				assets = append(assets, p)
				return filepath.SkipDir
			}
			if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "Pods") {
				return filepath.SkipDir
			}
			return nil
		})
		if e != nil {
			return IconResult{}, e
		}
	}
	asset := filepath.Join(root, "Resources", "Assets.xcassets")
	if len(assets) > 1 {
		return IconResult{}, fmt.Errorf("multiple asset catalogs; choose a project with one app catalog")
	}
	if len(assets) == 1 {
		asset = assets[0]
	}
	p := filepath.Join(asset, "AppIcon.appiconset", "AppIcon-1024.png")
	var b bytes.Buffer
	if e = png.Encode(&b, img); e != nil {
		return IconResult{}, e
	}
	if e = config.Atomic(p, b.Bytes()); e != nil {
		return IconResult{}, e
	}
	contents := filepath.Join(filepath.Dir(p), "Contents.json")
	e = config.Atomic(contents, []byte("{\"images\":[{\"idiom\":\"universal\",\"platform\":\"ios\",\"size\":\"1024x1024\",\"filename\":\"AppIcon-1024.png\"}],\"info\":{\"author\":\"xcode\",\"version\":1}}\n"))
	return IconResult{p, contents, had, flattenAlpha}, e
}
