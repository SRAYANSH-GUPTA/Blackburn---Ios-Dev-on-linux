package diagnostics

import (
	"context"
	"crypto/rand"
	"encoding/xml"
	"fmt"
	"path/filepath"
	"strings"

	"blackburn/internal/config"
)

var profileTemplates = map[string]string{
	"time-profiler": "Time Profiler",
	"allocations":   "Allocations",
	"leaks":         "Leaks",
	"hitches":       "Animation Hitches",
}

type ProfileOptions struct {
	UDID        string `json:"udid"`
	BundleID    string `json:"bundle_id"`
	Template    string `json:"template"`
	OutputPath  string `json:"output_path"`
	DurationSec int    `json:"duration_sec"`
	DryRun      bool   `json:"dry_run"`
}
type ProfileTable struct {
	Schema     string `json:"schema" xml:"schema,attr"`
	Attributes string `json:"attributes" xml:"attributes,attr"`
}
type ProfileSummary struct {
	SchemaVersion int            `json:"schema_version"`
	Template      string         `json:"template"`
	TracePath     string         `json:"trace_path"`
	RemoteTrace   string         `json:"remote_trace"`
	DurationSec   int            `json:"duration_sec"`
	Tables        []ProfileTable `json:"tables"`
	Commands      [][]string     `json:"commands"`
	RawTOC        string         `json:"raw_toc"`
	DryRun        bool           `json:"dry_run"`
}

func (c Client) RecordProfile(ctx context.Context, ep config.Endpoint, opts ProfileOptions) (ProfileSummary, error) {
	result := ProfileSummary{SchemaVersion: 1, Template: opts.Template, DurationSec: opts.DurationSec, DryRun: opts.DryRun}
	if err := validateEndpoint(ep); err != nil {
		return result, err
	}
	if strings.TrimSpace(opts.UDID) == "" || strings.TrimSpace(opts.BundleID) == "" {
		return result, fmt.Errorf("UDID and bundle ID are required")
	}
	template, ok := profileTemplates[opts.Template]
	if !ok {
		return result, fmt.Errorf("unknown profile template %q", opts.Template)
	}
	if result.DurationSec == 0 {
		result.DurationSec = 10
	}
	if result.DurationSec < 1 || result.DurationSec > 300 {
		return result, fmt.Errorf("duration must be 1..300 seconds")
	}
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		return result, err
	}
	result.RemoteTrace = fmt.Sprintf("/tmp/blackburn-profile-%x.trace", id)
	result.TracePath = result.RemoteTrace
	recordCmd := "target=$(xcrun simctl spawn " + quote(opts.UDID) + " launchctl list 2>/dev/null | awk -v b=" + quote(opts.BundleID) + ` '$1 ~ /^[0-9]+$/ && index($3, "UIKitApplication:" b "[") == 1 { print $1; exit }'); ` +
		`if [ -z "$target" ]; then app=$(xcrun simctl get_app_container ` + quote(opts.UDID) + " " + quote(opts.BundleID) + ` app 2>/dev/null || true); if [ -n "$app" ]; then target=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleExecutable' "$app/Info.plist" 2>/dev/null || true); fi; fi; ` +
		`if [ -z "$target" ]; then target=` + quote(opts.BundleID) + `; fi; ` +
		"xcrun xctrace record --template " + quote(template) + " --device " + quote(opts.UDID) + fmt.Sprintf(" --time-limit %ds --attach \"$target\" --output ", result.DurationSec) + quote(result.RemoteTrace)
	result.Commands = [][]string{
		ssh(ep, recordCmd),
		ssh(ep, "xcrun xctrace export --input "+quote(result.RemoteTrace)+" --toc"),
	}
	if opts.OutputPath != "" {
		local, err := filepath.Abs(opts.OutputPath)
		if err != nil {
			return result, err
		}
		result.TracePath = local
		result.Commands = append(result.Commands, []string{"scp", "-r", "-o", "BatchMode=yes", "--", ep.SSH + ":" + result.RemoteTrace, local})
	}
	if opts.DryRun {
		return result, nil
	}
	for i, cmd := range result.Commands {
		out, err := c.run(ctx, cmd)
		if err != nil {
			return result, err
		}
		if i == 1 {
			result.RawTOC = out
			var toc struct {
				XMLName xml.Name `xml:"trace-toc"`
				Runs    []struct {
					Tables []ProfileTable `xml:"data>table"`
				} `xml:"run"`
			}
			if err := xml.Unmarshal([]byte(out), &toc); err != nil {
				return result, fmt.Errorf("parse trace TOC: %w", err)
			}
			for _, run := range toc.Runs {
				result.Tables = append(result.Tables, run.Tables...)
			}
		}
	}
	return result, nil
}
