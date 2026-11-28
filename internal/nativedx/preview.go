package nativedx

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type FileStamp struct {
	Size            int64
	ModTimeUnixNano int64
}

var watchRoots = []string{"Sources", "Resources", "Config", "Tests", "project.yml"}

var previewSourceExts = map[string]bool{
	".swift": true, ".m": true, ".mm": true, ".h": true, ".c": true, ".cpp": true,
	".metal": true, ".storyboard": true, ".xib": true, ".xcstrings": true,
	".strings": true, ".stringsdict": true, ".plist": true, ".entitlements": true,
	".xcconfig": true, ".storekit": true, ".xcprivacy": true,
	".png": true, ".jpg": true, ".jpeg": true, ".svg": true, ".pdf": true,
}

func shouldSkipPreviewDir(name string) bool {
	switch name {
	case ".git", "DerivedData", ".build", ".blackburn", "Pods", "node_modules", ".vscode", ".idea", "xcuserdata", ".swiftpm":
		return true
	}
	return strings.HasSuffix(name, ".xcodeproj") || strings.HasSuffix(name, ".xcworkspace")
}

func isPreviewSourceFile(relSlash, name string) bool {
	switch name {
	case "Package.swift", "project.yml", "Info.plist":
		return true
	}
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".json" {
		return strings.Contains(relSlash, ".xcassets/")
	}
	return previewSourceExts[ext]
}

func walkSnapshot(base, root string, filter func(relSlash, name string) bool, result map[string]FileStamp) error {
	if _, err := os.Lstat(base); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	return filepath.WalkDir(base, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if file != root && shouldSkipPreviewDir(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if filter != nil && !filter(relSlash, entry.Name()) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		result[relSlash] = FileStamp{info.Size(), info.ModTime().UnixNano()}
		return nil
	})
}

func SnapshotTree(dir string) (map[string]FileStamp, error) {
	result := map[string]FileStamp{}
	filter := func(rel, name string) bool {
		first := strings.SplitN(rel, "/", 2)[0]
		for _, root := range watchRoots {
			if first == root {
				return true
			}
		}
		return isPreviewSourceFile(rel, name)
	}
	if err := walkSnapshot(dir, dir, filter, result); err != nil {
		return nil, err
	}
	return result, nil
}

func DiffSnapshots(prev, curr map[string]FileStamp) []string {
	var changed []string
	for name, stamp := range curr {
		if old, ok := prev[name]; !ok || old != stamp {
			changed = append(changed, name)
		}
	}
	for name := range prev {
		if _, ok := curr[name]; !ok {
			changed = append(changed, name)
		}
	}
	sort.Strings(changed)
	return changed
}

type PreviewBuildResult struct {
	Mode           string
	DurationMs     int64
	FallbackReason string
	ReboundSymbols int
	Message        string
	Err            error
}

type PreviewEvent struct {
	Mode           string `json:"Mode,omitempty"`
	DurationMs     int64  `json:"DurationMs,omitempty"`
	FallbackReason string `json:"FallbackReason,omitempty"`
	ReboundSymbols int    `json:"ReboundSymbols,omitempty"`
	Timestamp      time.Time
	Kind           string
	Changed        []string
	Message        string
	Error          string
	Screenshot     string `json:"Screenshot,omitempty"`
}

type PreviewOptions struct {
	BuildDetail            func(context.Context, []string) PreviewBuildResult
	AfterBuildWithResult   func(context.Context, PreviewBuildResult) (string, error)
	Dir, Scheme, UDID      string
	PollInterval, Debounce time.Duration
	DryRun                 bool
	InitialBuild           bool
	Snapshot               func(string) (map[string]FileStamp, error)
	After                  func(time.Duration) <-chan time.Time
	AfterBuild             func(context.Context) (string, error)
	OnEvent                func(PreviewEvent)
}

func PreviewLoop(ctx context.Context, opts PreviewOptions, buildFn func(context.Context, []string) error) error {
	var detail PreviewBuildResult
	emit := func(kind string, changed []string, message string, err error, screenshot string) {
		event := PreviewEvent{Timestamp: time.Now(), Kind: kind, Changed: changed, Message: message, Screenshot: screenshot}
		if kind == "built" || kind == "error" {
			event.Mode, event.DurationMs, event.FallbackReason, event.ReboundSymbols = detail.Mode, detail.DurationMs, detail.FallbackReason, detail.ReboundSymbols
			if detail.Message != "" {
				event.Message = detail.Message
				if screenshot == "" && err == nil && strings.Contains(message, "screenshot unavailable:") {
					event.Message += strings.TrimPrefix(message, "Build completed")
				}
			}
		}
		if err != nil {
			event.Error = err.Error()
		}
		if opts.OnEvent != nil {
			opts.OnEvent(event)
		}
	}
	ready := "Watching project.yml, Package.swift, Swift sources and resources"
	if opts.DryRun {
		emit("ready", nil, ready, nil, "")
		return nil
	}
	if opts.Snapshot == nil {
		opts.Snapshot = SnapshotTree
	}
	if opts.After == nil {
		opts.After = time.After
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 300 * time.Millisecond
	}
	if opts.Debounce <= 0 {
		opts.Debounce = 400 * time.Millisecond
	}
	if buildFn == nil && opts.BuildDetail == nil {
		return fmt.Errorf("preview build function is required")
	}
	prev, err := opts.Snapshot(opts.Dir)
	if err != nil {
		emit("error", nil, "Initial snapshot failed", err, "")
		return err
	}
	emit("ready", nil, ready, nil, "")
	type buildOutcome struct {
		detail  PreviewBuildResult
		shot    string
		shotErr error
		err     error
	}
	var built <-chan buildOutcome
	var building []string
	startBuild := func(files []string) {
		result := make(chan buildOutcome, 1)
		built = result
		go func(files []string) {
			var d PreviewBuildResult
			var err error
			if opts.BuildDetail != nil {
				d = opts.BuildDetail(ctx, files)
				err = d.Err
			} else {
				err = buildFn(ctx, files)
			}
			var shot string
			var shotErr error
			if err == nil && opts.AfterBuildWithResult != nil {
				shot, shotErr = opts.AfterBuildWithResult(ctx, d)
			} else if err == nil && opts.AfterBuild != nil {
				shot, shotErr = opts.AfterBuild(ctx)
			}
			result <- buildOutcome{detail: d, shot: shot, shotErr: shotErr, err: err}
		}(files)
	}
	if opts.InitialBuild {
		building = []string{"initial"}
		emit("changed", building, "Building initial preview...", nil, "")
		startBuild(building)
	}
	poll := opts.After(opts.PollInterval)
	var debounce <-chan time.Time
	pending := map[string]bool{}
	due := false
	for {
		select {
		case <-ctx.Done():
			// Join the worker before its owner closes the shared SSH session.
			if built != nil && opts.BuildDetail != nil {
				<-built
			}
			return nil
		case <-poll:
			curr, err := opts.Snapshot(opts.Dir)
			if err != nil {
				saved := detail
				detail = PreviewBuildResult{}
				emit("error", nil, "Snapshot failed", err, "")
				detail = saved
			} else {
				changed := DiffSnapshots(prev, curr)
				prev = curr
				if len(changed) > 0 {
					for _, file := range changed {
						pending[file] = true
					}
					emit("changed", changed, "Files changed", nil, "")
					debounce = opts.After(opts.Debounce)
					due = false
				}
			}
			poll = opts.After(opts.PollInterval)
		case <-debounce:
			debounce = nil
			due = true
		case res := <-built:
			detail = res.detail
			built = nil
			if ctx.Err() != nil {
				return nil
			}
			if res.err != nil {
				emit("error", building, "Build failed", res.err, "")
			} else {
				msg := "Build completed"
				if res.shotErr != nil {
					msg = "Build completed (screenshot unavailable: " + res.shotErr.Error() + ")"
				}
				emit("built", building, msg, nil, res.shot)
			}
		}
		if due && built == nil && len(pending) > 0 {
			building = make([]string, 0, len(pending))
			for file := range pending {
				building = append(building, file)
			}
			sort.Strings(building)
			pending = map[string]bool{}
			due = false
			startBuild(building)
		}
	}
}
