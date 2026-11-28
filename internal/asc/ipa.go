package asc

import (
	"archive/zip"
	"bytes"
	"debug/macho"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"image/png"
	"io"
	"path"
	"strings"
)

var ErrIncompatiblePlatform = errors.New("IPA is not a valid arm64 iOS device archive")

type IPAReport struct {
	Path        string `json:"path"`
	AppName     string `json:"app_name"`
	Executable  string `json:"executable"`
	BinaryPlist bool   `json:"binary_plist"`
	Arm64       bool   `json:"arm64"`
	Provisioned bool   `json:"provisioned"`
	HasIcons    bool   `json:"has_icons"`
}

func zipBytes(f *zip.File, limit uint64) ([]byte, error) {
	if f.UncompressedSize64 > limit {
		return nil, fmt.Errorf("archive entry too large: %s", f.Name)
	}
	r, e := f.Open()
	if e != nil {
		return nil, e
	}
	defer r.Close()
	b, e := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if uint64(len(b)) > limit {
		return nil, fmt.Errorf("archive entry too large")
	}
	return b, e
}
func executableFromPlist(b []byte) (string, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	depth := 0
	key := ""
	exe := ""
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("invalid Info.plist XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "dict" {
				depth++
			}
			if depth == 1 && t.Name.Local == "key" {
				if err = d.DecodeElement(&key, &t); err != nil {
					return "", err
				}
			} else if depth == 1 && key == "CFBundleExecutable" {
				if t.Name.Local != "string" {
					return "", fmt.Errorf("invalid CFBundleExecutable")
				}
				if err = d.DecodeElement(&exe, &t); err != nil {
					return "", err
				}
				key = ""
			}
		case xml.EndElement:
			if t.Name.Local == "dict" {
				depth--
			}
		}
	}
	if exe != "" && (path.Base(exe) != exe || exe == "." || exe == "..") {
		return "", fmt.Errorf("invalid CFBundleExecutable path")
	}
	return exe, nil
}
func iosExecutable(b []byte) bool {
	check := func(f *macho.File) bool {
		if f.Cpu != macho.CpuArm64 || f.Type != macho.TypeExec {
			return false
		}
		device := false
		for _, load := range f.Loads {
			raw := load.Raw()
			if len(raw) < 8 {
				return false
			}
			cmd := f.ByteOrder.Uint32(raw[:4])
			if cmd == 0x32 {
				if len(raw) < 24 || f.ByteOrder.Uint32(raw[8:12]) != 1 {
					return false
				}
				device = true
			}
			if cmd == 0x24 {
				if len(raw) < 16 {
					return false
				}
				device = true
			}
		}
		return device
	}
	if f, e := macho.NewFile(bytes.NewReader(b)); e == nil {
		defer f.Close()
		return check(f)
	}
	if f, e := macho.NewFatFile(bytes.NewReader(b)); e == nil {
		defer f.Close()
		for _, a := range f.Arches {
			if check(a.File) {
				return true
			}
		}
	}
	return false
}

func isExecutable(b []byte) bool {
	if f, err := macho.NewFile(bytes.NewReader(b)); err == nil {
		defer f.Close()
		return f.Type == macho.TypeExec
	}
	if f, err := macho.NewFatFile(bytes.NewReader(b)); err == nil {
		defer f.Close()
		for _, a := range f.Arches {
			if a.File.Type == macho.TypeExec {
				return true
			}
		}
	}
	return false
}
func ValidateIPA(ipaPath string) (IPAReport, error) {
	report := IPAReport{Path: ipaPath}
	z, err := zip.OpenReader(ipaPath)
	if err != nil {
		return report, err
	}
	defer z.Close()
	files := map[string]*zip.File{}
	app := ""
	for _, f := range z.File {
		parts := strings.Split(f.Name, "/")
		if len(parts) < 3 || parts[0] != "Payload" || !strings.HasSuffix(parts[1], ".app") {
			continue
		}
		root := "Payload/" + parts[1] + "/"
		if app != "" && app != root {
			return report, fmt.Errorf("IPA must contain one main app")
		}
		app = root
		if _, ok := files[f.Name]; ok {
			return report, fmt.Errorf("duplicate archive entry")
		}
		files[f.Name] = f
	}
	if app == "" {
		return report, ErrIncompatiblePlatform
	}
	report.AppName = strings.TrimSuffix(path.Base(strings.TrimSuffix(app, "/")), ".app")
	plist := files[app+"Info.plist"]
	if plist == nil {
		return report, fmt.Errorf("missing Info.plist")
	}
	b, err := zipBytes(plist, 4<<20)
	if err != nil {
		return report, err
	}
	report.BinaryPlist = bytes.HasPrefix(b, []byte("bplist00"))
	exe := ""
	if !report.BinaryPlist {
		if !bytes.Contains(b, []byte("<plist")) {
			return report, fmt.Errorf("Info.plist is neither XML1 nor binary plist")
		}
		exe, err = executableFromPlist(b)
		if err != nil {
			return report, err
		}
	}
	if exe != "" {
		f := files[app+exe]
		if f == nil {
			return report, fmt.Errorf("missing main executable")
		}
		b, err = zipBytes(f, 512<<20)
		if err != nil {
			return report, err
		}
		report.Arm64 = iosExecutable(b)
		report.Executable = exe
	} else {
		var largest uint64
		for name, f := range files {
			rel := strings.TrimPrefix(name, app)
			if strings.Contains(rel, "/") || f.UncompressedSize64 <= largest {
				continue
			}
			r, e := f.Open()
			if e != nil {
				return report, e
			}
			var magic [4]byte
			_, e = io.ReadFull(r, magic[:])
			r.Close()
			if e != nil {
				continue
			}
			switch binary.BigEndian.Uint32(magic[:]) {
			case 0xfeedface, 0xfeedfacf, 0xcefaedfe, 0xcffaedfe, 0xcafebabe, 0xbebafeca:
			default:
				continue
			}
			candidate, e := zipBytes(f, 512<<20)
			if e != nil {
				return report, e
			}
			if isExecutable(candidate) {
				largest = f.UncompressedSize64
				report.Arm64 = iosExecutable(candidate)
				report.Executable = rel
			}
		}
	}
	if !report.Arm64 {
		return report, ErrIncompatiblePlatform
	}
	profile := files[app+"embedded.mobileprovision"]
	if profile == nil || profile.UncompressedSize64 == 0 {
		return report, fmt.Errorf("missing or empty embedded.mobileprovision")
	}
	if b, err = zipBytes(profile, 16<<20); err != nil || len(b) == 0 {
		if err == nil {
			err = fmt.Errorf("empty embedded.mobileprovision")
		}
		return report, err
	}
	report.Provisioned = true
	for name, f := range files {
		rel := strings.TrimPrefix(name, app)
		if rel == "Assets.car" && f.UncompressedSize64 > 0 {
			report.HasIcons = true
		}
		if !strings.Contains(rel, "/") && strings.HasPrefix(rel, "AppIcon") && strings.HasSuffix(strings.ToLower(rel), ".png") {
			b, err = zipBytes(f, 32<<20)
			if err != nil {
				return report, err
			}
			cfg, e := png.DecodeConfig(bytes.NewReader(b))
			if e != nil {
				return report, e
			}
			if cfg.Width > 16384 || cfg.Height > 16384 {
				return report, fmt.Errorf("icon dimensions too large")
			}
			if len(b) < 26 {
				return report, fmt.Errorf("invalid PNG")
			}
			if b[25] == 4 || b[25] == 6 {
				return report, fmt.Errorf("App Store icon %s has an alpha channel", rel)
			}
			for off := 8; off+12 <= len(b); {
				n := int(binary.BigEndian.Uint32(b[off : off+4]))
				if n > len(b)-off-12 {
					return report, fmt.Errorf("invalid PNG chunk")
				}
				if string(b[off+4:off+8]) == "tRNS" {
					return report, fmt.Errorf("App Store icon %s has transparency", rel)
				}
				off += 12 + n
			}
			report.HasIcons = true
		}
	}
	if !report.HasIcons {
		return report, fmt.Errorf("missing Assets.car or AppIcon PNG")
	}
	return report, nil
}
