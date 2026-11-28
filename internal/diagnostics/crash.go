// Package diagnostics reads Apple crash reports and records Instruments traces.
package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"blackburn/internal/config"
)

type Runner func(ctx context.Context, args, env []string) (string, error)
type Client struct {
	Run Runner
	Env []string
}
type CrashHeader struct {
	AppName    string `json:"app_name"`
	BundleID   string `json:"bundle_id"`
	Timestamp  string `json:"timestamp"`
	OSVersion  string `json:"os_version"`
	IncidentID string `json:"incident_id"`
}
type ExceptionInfo struct {
	Type    string `json:"type"`
	Signal  string `json:"signal"`
	Subtype string `json:"subtype"`
	Codes   string `json:"codes"`
}
type UsedImage struct {
	Index int    `json:"index"`
	Base  uint64 `json:"base"`
	Size  uint64 `json:"size"`
	UUID  string `json:"uuid"`
	Path  string `json:"path"`
	Name  string `json:"name"`
	Arch  string `json:"arch"`
}
type CrashFrame struct {
	ImageIndex     int    `json:"imageIndex"`
	ImageOffset    uint64 `json:"imageOffset"`
	Symbol         string `json:"symbol"`
	SymbolLocation uint64 `json:"symbolLocation"`
	SourceFile     string `json:"sourceFile"`
	SourceLine     int    `json:"sourceLine"`
	Address        string `json:"address"`
	Resolved       string `json:"resolved"`
}
type CrashReport struct {
	Header         CrashHeader   `json:"header"`
	Exception      ExceptionInfo `json:"exception"`
	Termination    string        `json:"termination"`
	FaultingThread int           `json:"faulting_thread"`
	Frames         []CrashFrame  `json:"frames"`
	UsedImages     []UsedImage   `json:"used_images"`
}
type CrashFile struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	ModTime string `json:"mod_time"`
	Size    int64  `json:"size"`
}
type SymbolicatedReport struct {
	Report   CrashReport `json:"report"`
	DSYMPath string      `json:"dsym_path"`
	DSYMUUID string      `json:"dsym_uuid"`
	Commands [][]string  `json:"commands"`
	DryRun   bool        `json:"dry_run"`
}

func ParseIPS(raw []byte) (CrashReport, error) {
	var report CrashReport
	dec := json.NewDecoder(bytes.NewReader(raw))
	objects := 0
	payload := false
	for {
		var obj struct {
			AppName    string `json:"app_name"`
			ProcName   string `json:"procName"`
			BundleID   string `json:"bundleID"`
			BundleInfo struct {
				ID string `json:"CFBundleIdentifier"`
			} `json:"bundleInfo"`
			Timestamp        string          `json:"timestamp"`
			CaptureTime      string          `json:"captureTime"`
			OSVersion        json.RawMessage `json:"os_version"`
			OSVersionPayload struct {
				Train string `json:"train"`
			} `json:"osVersion"`
			IncidentID  string        `json:"incident_id"`
			Incident    string        `json:"incident"`
			Exception   ExceptionInfo `json:"exception"`
			Termination struct {
				Namespace string          `json:"namespace"`
				Code      json.RawMessage `json:"code"`
				Indicator string          `json:"indicator"`
			} `json:"termination"`
			FaultingThread int         `json:"faultingThread"`
			UsedImages     []UsedImage `json:"usedImages"`
			Threads        []struct {
				Frames []CrashFrame `json:"frames"`
			} `json:"threads"`
		}
		if err := dec.Decode(&obj); err != nil {
			if err == io.EOF {
				break
			}
			return report, fmt.Errorf("parse IPS: %w", err)
		}
		objects++
		set := func(dst *string, values ...string) {
			if *dst == "" {
				for _, v := range values {
					if v != "" {
						*dst = v
						break
					}
				}
			}
		}
		set(&report.Header.AppName, obj.AppName, obj.ProcName)
		set(&report.Header.BundleID, obj.BundleID, obj.BundleInfo.ID)
		set(&report.Header.Timestamp, obj.Timestamp, obj.CaptureTime)
		set(&report.Header.IncidentID, obj.IncidentID, obj.Incident)
		var osVersion string
		if len(obj.OSVersion) > 0 {
			if err := json.Unmarshal(obj.OSVersion, &osVersion); err != nil {
				return report, fmt.Errorf("parse os_version: %w", err)
			}
		}
		set(&report.Header.OSVersion, osVersion, obj.OSVersionPayload.Train)
		if obj.Threads != nil || obj.UsedImages != nil {
			if payload {
				return report, fmt.Errorf("multiple IPS payloads")
			}
			payload = true
			report.Exception = obj.Exception
			report.FaultingThread = obj.FaultingThread
			report.UsedImages = obj.UsedImages
			for i := range report.UsedImages {
				report.UsedImages[i].Index = i
			}
			code := strings.Trim(string(obj.Termination.Code), "\"")
			report.Termination = strings.TrimSpace(strings.Join([]string{obj.Termination.Namespace, code, obj.Termination.Indicator}, " "))
			if obj.FaultingThread < 0 || obj.FaultingThread >= len(obj.Threads) {
				return report, fmt.Errorf("faulting thread %d out of range", obj.FaultingThread)
			}
			report.Frames = obj.Threads[obj.FaultingThread].Frames
		}
	}
	if objects == 0 || !payload {
		return report, fmt.Errorf("IPS has no crash payload")
	}
	for i := range report.Frames {
		f := &report.Frames[i]
		if f.ImageIndex >= 0 && f.ImageIndex < len(report.UsedImages) {
			base := report.UsedImages[f.ImageIndex].Base
			if f.ImageOffset > ^uint64(0)-base {
				return report, fmt.Errorf("frame address overflow")
			}
			f.Address = fmt.Sprintf("0x%x", base+f.ImageOffset)
		}
	}
	return report, nil
}

func validateEndpoint(ep config.Endpoint) error {
	if ep.Provider != "macbox" && ep.Provider != "remote-mac" {
		return fmt.Errorf("diagnostics requires a macbox or remote-mac endpoint")
	}
	if ep.SSH == "" || strings.HasPrefix(ep.SSH, "-") || strings.ContainsAny(ep.SSH, " \t\r\n\x00") {
		return fmt.Errorf("invalid SSH alias")
	}
	return nil
}
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func guestPath(s string) string {
	if strings.HasPrefix(s, "~/") {
		return `"$HOME"/` + quote(s[2:])
	}
	return quote(s)
}
func ssh(ep config.Endpoint, script string) []string {
	return []string{"ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", ep.SSH, script}
}
func (c Client) run(ctx context.Context, args []string) (string, error) {
	if c.Run != nil {
		return c.Run(ctx, args, c.Env)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = append(os.Environ(), c.Env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", args[0], err, out)
	}
	return string(out), nil
}
func (c Client) ListCrashes(ctx context.Context, ep config.Endpoint, appFilter string) ([]CrashFile, error) {
	if err := validateEndpoint(ep); err != nil {
		return nil, err
	}
	script := `import datetime, glob, json, os, sys
files = []
for path in glob.glob(os.path.expanduser('~/Library/Logs/DiagnosticReports/*.ips')):
    if sys.argv[1].lower() not in os.path.basename(path).lower():
        continue
    st = os.stat(path)
    files.append(dict(name=os.path.basename(path), path=path, mod_time=datetime.datetime.fromtimestamp(st.st_mtime, datetime.timezone.utc).isoformat(), size=st.st_size))
print(json.dumps(files))`
	out, err := c.run(ctx, ssh(ep, "python3 -c "+quote(script)+" "+quote(appFilter)))
	if err != nil {
		return nil, err
	}
	var files []CrashFile
	if err := json.Unmarshal([]byte(out), &files); err != nil {
		return nil, fmt.Errorf("parse crash list: %w", err)
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].ModTime == files[j].ModTime {
			return files[i].Name < files[j].Name
		}
		return files[i].ModTime > files[j].ModTime
	})
	return files, nil
}

var uuidLine = regexp.MustCompile(`(?m)UUID:\s*([[:xdigit:]-]+)\s+\(([^)]+)\)`)
var sourceLocation = regexp.MustCompile(`\(([^()]*):([0-9]+)\)(?:\s*\+.*)?$`)

func normalizedUUID(s string) string { return strings.ToLower(strings.ReplaceAll(s, "-", "")) }
func (c Client) Symbolicate(ctx context.Context, ep config.Endpoint, ipsPath, dsymPath string, dryRun bool) (SymbolicatedReport, error) {
	result := SymbolicatedReport{DSYMPath: dsymPath, DryRun: dryRun}
	if err := validateEndpoint(ep); err != nil {
		return result, err
	}
	var raw []byte
	var err error
	if strings.HasPrefix(ipsPath, "~/Library/") || strings.HasPrefix(ipsPath, "remote:") {
		cmd := ssh(ep, "cat "+guestPath(strings.TrimPrefix(ipsPath, "remote:")))
		result.Commands = append(result.Commands, cmd)
		if dryRun {
			return result, nil
		}
		var out string
		out, err = c.run(ctx, cmd)
		raw = []byte(out)
	} else {
		raw, err = os.ReadFile(ipsPath)
	}
	if err != nil {
		return result, err
	}
	result.Report, err = ParseIPS(raw)
	if err != nil {
		return result, err
	}
	var uuids [][]string
	if dsymPath != "" {
		cmd := ssh(ep, "xcrun dwarfdump --uuid "+guestPath(dsymPath))
		result.Commands = append(result.Commands, cmd)
		if !dryRun {
			out, e := c.run(ctx, cmd)
			if e != nil {
				return result, e
			}
			uuids = uuidLine.FindAllStringSubmatch(out, -1)
			if len(uuids) == 0 {
				return result, fmt.Errorf("dSYM contains no UUIDs")
			}
		}
	}
	for imageIndex, img := range result.Report.UsedImages {
		var indices []int
		var addresses []string
		for i, frame := range result.Report.Frames {
			if frame.ImageIndex == imageIndex && (frame.Symbol == "" || img.Name == result.Report.Header.AppName) {
				indices = append(indices, i)
				addresses = append(addresses, frame.Address)
			}
		}
		if len(indices) == 0 {
			continue
		}
		arch := img.Arch
		if arch == "" {
			arch = ep.Architecture
		}
		if arch != "arm64" && arch != "arm64e" && arch != "x86_64" {
			return result, fmt.Errorf("unsupported image architecture %q", arch)
		}
		if dsymPath != "" && !dryRun {
			matched := false
			for _, u := range uuids {
				if normalizedUUID(u[1]) == normalizedUUID(img.UUID) && u[2] == arch {
					matched = true
					result.DSYMUUID = u[1]
					break
				}
			}
			if !matched {
				return result, fmt.Errorf("dSYM UUID does not match image %s (%s)", img.Name, img.UUID)
			}
		}
		binary := guestPath(img.Path)
		prefix := ""
		if dsymPath != "" {
			// Select the named binary, requiring a unique fallback for renamed app executables.
			dir := guestPath(strings.TrimRight(dsymPath, "/") + "/Contents/Resources/DWARF")
			prefix = "set -- " + dir + "/*; bin=" + dir + "/" + quote(img.Name) + "; if [ ! -f \"$bin\" ]; then [ \"$#\" -eq 1 ] && [ -f \"$1\" ] || exit 1; bin=$1; fi; "
			binary = `"$bin"`
		}
		cmd := ssh(ep, prefix+"xcrun atos -arch "+quote(arch)+" -o "+binary+fmt.Sprintf(" -l 0x%x ", img.Base)+strings.Join(addresses, " "))
		result.Commands = append(result.Commands, cmd)
		if dryRun {
			continue
		}
		out, e := c.run(ctx, cmd)
		if e != nil {
			return result, e
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if len(lines) != len(indices) {
			return result, fmt.Errorf("atos returned %d lines for %d frames", len(lines), len(indices))
		}
		for j, i := range indices {
			f := &result.Report.Frames[i]
			f.Resolved = strings.TrimSpace(lines[j])
			if m := sourceLocation.FindStringSubmatch(f.Resolved); m != nil {
				f.SourceFile = m[1]
				f.SourceLine, _ = strconv.Atoi(m[2])
			}
		}
	}
	return result, nil
}
