package ide

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateMergesAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, ".vscode")
	os.Mkdir(base, 0700)
	original := `{// retain me in backup
 "version":"0.2.0", "inputs":[{"id":"user"}], "configurations":[{"name":"User","type":"go"},{"name":"` + LaunchName + `","presentation":{"hidden":true},"env":{"USER_ENV":"keep"}}],}`
	os.WriteFile(filepath.Join(base, "launch.json"), []byte(original), 0600)
	os.WriteFile(filepath.Join(base, "tasks.json"), []byte(`{"tasks":[{"label":"User","command":"echo"}],"inputs":[{"id":"keep"}]}`), 0600)
	os.WriteFile(filepath.Join(base, "settings.json"), []byte(`{"editor.fontSize":17,"dart.hotReloadOnSave":"all"}`), 0600)
	o := Options{"headless", "blackburn", "x86_64", dir}
	if err := Generate(dir, o); err != nil {
		t.Fatal(err)
	}
	before := map[string]string{}
	for _, name := range []string{"launch.json", "tasks.json", "settings.json", ShimName} {
		b, _ := os.ReadFile(filepath.Join(base, name))
		before[name] = string(b)
	}
	if err := Generate(dir, o); err != nil {
		t.Fatal(err)
	}
	for name, want := range before {
		b, _ := os.ReadFile(filepath.Join(base, name))
		if string(b) != want {
			t.Fatalf("%s not idempotent", name)
		}
	}
	b, _ := os.ReadFile(filepath.Join(base, "launch.json.blackburn-backup"))
	if string(b) != original {
		t.Fatal("original JSONC backup lost")
	}
	launch, _ := Decode([]byte(before["launch.json"]))
	entries := launch["configurations"].([]any)
	if len(entries) != 2 || len(launch["inputs"].([]any)) != 1 {
		t.Fatal(launch)
	}
	generated := entries[1].(map[string]any)
	if generated["env"].(map[string]any)["USER_ENV"] != "keep" || generated["presentation"] == nil || generated["preLaunchTask"] != ReadyTask {
		t.Fatal(generated)
	}
	if !strings.Contains(before["launch.json"], UDIDToken) {
		t.Fatal("static device")
	}
	tasks, _ := Decode([]byte(before["tasks.json"]))
	if len(tasks["tasks"].([]any)) != 3 || tasks["inputs"] == nil {
		t.Fatal(tasks)
	}
	settings, _ := Decode([]byte(before["settings.json"]))
	if settings["editor.fontSize"] != float64(17) || settings["dart.hotReloadOnSave"] != "all" {
		t.Fatal(settings)
	}
}
func TestGenerateRefusesUnsafeInputBeforeWrites(t *testing.T) {
	for _, bad := range []string{`[]`, `{"tasks":{}}`, `{"tasks":[`, `null`, `{/* unterminated`} {
		t.Run(bad, func(t *testing.T) {
			dir := t.TempDir()
			base := filepath.Join(dir, ".vscode")
			os.Mkdir(base, 0700)
			os.WriteFile(filepath.Join(base, "tasks.json"), []byte(bad), 0600)
			if err := Generate(dir, Options{"headless", "blackburn", "x86_64", dir}); err == nil {
				t.Fatal("accepted malformed config")
			}
			if _, err := os.Stat(filepath.Join(base, "launch.json")); !os.IsNotExist(err) {
				t.Fatal("partial write")
			}
		})
	}
}
func TestAdapterConflictAndSymlink(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, ".vscode")
	os.Mkdir(base, 0700)
	settings := filepath.Join(base, "settings.json")
	os.WriteFile(settings, []byte(`{"dart.customDartDapPath":"user.dart"}`), 0600)
	if err := Generate(dir, Options{}); err == nil {
		t.Fatal("adapter overwritten")
	}
	os.Remove(settings)
	other := filepath.Join(t.TempDir(), "user.json")
	os.WriteFile(other, []byte(`{}`), 0600)
	os.Symlink(other, settings)
	if err := Generate(dir, Options{}); err == nil {
		t.Fatal("symlink overwritten")
	}
}
func TestJSONCStringsAndEscapes(t *testing.T) {
	doc, err := Decode([]byte(`{"url":"http://host/a//b/*c*/",/* comment */"quote":"\"", "list":[1,],}`))
	if err != nil {
		t.Fatal(err)
	}
	if doc["url"] != "http://host/a//b/*c*/" || doc["quote"] != "\"" {
		t.Fatal(doc)
	}
}
func TestEvents(t *testing.T) {
	events := RestartEvents("guest restart", "SIM-1")
	if len(events) != 2 || events[0].Event != "session.restarting" || events[1].Event != "debug.invalidated" {
		t.Fatal(events)
	}
	b, err := json.Marshal(events)
	if err != nil || !strings.Contains(string(b), `"reattach_required":true`) {
		t.Fatal(string(b), err)
	}
}
func TestDiscoverForwardedServices(t *testing.T) {
	log := `The Dart VM service is listening on http://127.0.0.1:9999/guest=/
vm-service: ws://127.0.0.1:12345/a%2Fb=/ws?key=keep
vm-service: ws://127.0.0.1:12345/a%2Fb=/ws?key=keep
BLACKBURN_READY http://localhost:8181/auth=/
vm-service: ws://0.0.0.0:8888/no/ws
vm-service: ws://127.0.0.1:99999/no/ws
vm-service: ws://127.0.0.1:0/no/ws
vm-service: ws://127.0.0.1:8181/
`
	got := DiscoverServices(log)
	want := []string{"ws://127.0.0.1:12345/a%2Fb=/ws?key=keep", "ws://localhost:8181/auth=/ws"}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatal(got)
		}
	}
}

func TestRegenerateWithAnotherMode(t *testing.T) {
	dir := t.TempDir()
	if err := Generate(dir, Options{"headless", "blackburn", "x86_64", dir}); err != nil {
		t.Fatal(err)
	}
	if err := Generate(dir, Options{"hybrid", "my-air", "arm64", dir}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".vscode/launch.json"))
	doc, _ := Decode(b)
	entries := doc["configurations"].([]any)
	if len(entries) != 1 {
		t.Fatal(entries)
	}
	env := entries[0].(map[string]any)["env"].(map[string]any)
	if env["XCROSS_SIMULATOR_HOST"] != "my-air" || env["XCROSS_SIMULATOR_ARCH"] != "arm64" {
		t.Fatal(env)
	}
	b, _ = os.ReadFile(filepath.Join(dir, ".vscode/tasks.json"))
	if !strings.Contains(string(b), "--mode=hybrid") {
		t.Fatal(string(b))
	}
}

func TestGeneratedUsesBundledTools(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(t.TempDir(), "checkout with spaces")
	if err := Generate(dir, Options{Mode: "headless", Host: "blackburn", Arch: "x86_64", Root: root}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".vscode", "tasks.json"))
	var tasks struct {
		Tasks []struct {
			Command string `json:"command"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(b, &tasks); err != nil {
		t.Fatal(err)
	}
	if tasks.Tasks[0].Command != filepath.Join(root, "bin", "blackburn") || tasks.Tasks[1].Command != filepath.Join(root, "bin", "xcross") {
		t.Fatal(string(b))
	}
	b, _ = os.ReadFile(filepath.Join(dir, ".vscode", ShimName))
	if !strings.Contains(string(b), root) || strings.Contains(string(b), "Process.start('xcross'") {
		t.Fatal(string(b))
	}
}

func TestGenerateMultiProject(t *testing.T) {
	for _, framework := range []string{"react-native", "native"} {
		t.Run(framework, func(t *testing.T) {
			dir := t.TempDir()
			base := filepath.Join(dir, ".vscode")
			os.Mkdir(base, 0700)
			original := `{// keep original JSONC
 "configurations":[{"name":"User","type":"go"}],}`
			os.WriteFile(filepath.Join(base, "launch.json"), []byte(original), 0600)
			settings := `{"dart.customDartDapPath":"my-adapter.dart","user":true}`
			os.WriteFile(filepath.Join(base, "settings.json"), []byte(settings), 0600)
			root := filepath.Join(t.TempDir(), "tools with spaces")
			o := MultiOptions{Framework: framework, Mode: "headless", Host: "blackburn", Arch: "x86_64", Root: root, Scheme: "Demo", MetroPort: 8101}
			if err := GenerateProject(dir, o); err != nil {
				t.Fatal(err)
			}
			first := map[string]string{}
			for _, name := range []string{"launch.json", "tasks.json"} {
				b, _ := os.ReadFile(filepath.Join(base, name))
				first[name] = string(b)
			}
			if err := GenerateProject(dir, o); err != nil {
				t.Fatal(err)
			}
			for name, want := range first {
				b, _ := os.ReadFile(filepath.Join(base, name))
				if string(b) != want {
					t.Fatal("not idempotent", name)
				}
			}
			b, _ := os.ReadFile(filepath.Join(base, "launch.json.blackburn-backup"))
			if string(b) != original {
				t.Fatal("lost JSONC backup", string(b))
			}
			b, _ = os.ReadFile(filepath.Join(base, "settings.json"))
			if string(b) != settings {
				t.Fatal("Dart settings changed", string(b))
			}
			if _, err := os.Stat(filepath.Join(base, ShimName)); !os.IsNotExist(err) {
				t.Fatal("created Dart shim")
			}
			tasks, err := Decode([]byte(first["tasks.json"]))
			if err != nil {
				t.Fatal(err)
			}
			entries := tasks["tasks"].([]any)
			wantTasks := 3
			if framework == "native" {
				wantTasks = 4
			}
			if len(entries) != wantTasks {
				t.Fatal(entries)
			}
			for _, entry := range entries {
				if entry.(map[string]any)["command"] != filepath.Join(root, "bin", "blackburn") {
					t.Fatal(entry)
				}
			}
			want := NativeLaunchName
			if framework == "react-native" {
				want = RNLaunchName
			}
			if !strings.Contains(first["launch.json"], want) || !strings.Contains(first["launch.json"], "User") {
				t.Fatal(first)
			}
		})
	}
}
func TestGenerateMultiValidatesBeforeWrites(t *testing.T) {
	for _, bad := range []string{`[]`, `{"tasks":{}}`, `null`, `{"tasks":[`} {
		dir := t.TempDir()
		base := filepath.Join(dir, ".vscode")
		os.Mkdir(base, 0700)
		os.WriteFile(filepath.Join(base, "tasks.json"), []byte(bad), 0600)
		if err := GenerateProject(dir, MultiOptions{Framework: "native"}); err == nil {
			t.Fatal("accepted", bad)
		}
		if _, err := os.Stat(filepath.Join(base, "launch.json")); !os.IsNotExist(err) {
			t.Fatal("partial write")
		}
	}
	dir := t.TempDir()
	other := t.TempDir()
	os.Symlink(other, filepath.Join(dir, ".vscode"))
	if err := GenerateProject(dir, MultiOptions{Framework: "react-native"}); err == nil {
		t.Fatal("accepted symlink")
	}
	if err := GenerateProject(t.TempDir(), MultiOptions{Framework: "unknown"}); err == nil {
		t.Fatal("accepted framework")
	}
}
func TestGenerateProjectFlutterDelegation(t *testing.T) {
	dir := t.TempDir()
	if err := GenerateProject(dir, MultiOptions{Framework: "flutter", Mode: "headless", Host: "blackburn", Arch: "x86_64", Root: dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".vscode", ShimName)); err != nil {
		t.Fatal(err)
	}
}

func TestNativeBuildServerAndLLDB(t *testing.T) {
	for _, guest := range []string{"", "/Users/developer/checkout with spaces"} {
		t.Run(guest, func(t *testing.T) {
			dir := t.TempDir()
			opts := MultiOptions{Framework: "native", Root: t.TempDir(), Mode: "headless", Scheme: "Demo", GuestWorkspace: guest}
			if e := GenerateProject(dir, opts); e != nil {
				t.Fatal(e)
			}
			bspPath := filepath.Join(dir, "buildServer.json")
			b, e := os.ReadFile(bspPath)
			if e != nil {
				t.Fatal(e)
			}
			var bsp map[string]any
			if e = json.Unmarshal(b, &bsp); e != nil {
				t.Fatal(e)
			}
			remote := bsp["blackburnWorkspace"].(string)
			if guest != "" && remote != guest || guest == "" && !strings.HasPrefix(remote, ".blackburn/workspaces/") || bsp["scheme"] != "Demo" {
				t.Fatal(bsp)
			}
			argv := bsp["argv"].([]any)
			if argv[0] != "blackburn" || argv[1] != "lsp" || argv[3] != dir {
				t.Fatal(argv)
			}
			launchBytes, _ := os.ReadFile(filepath.Join(dir, ".vscode", "launch.json"))
			launch, e := Decode(launchBytes)
			if e != nil {
				t.Fatal(e)
			}
			found := false
			for _, entry := range launch["configurations"].([]any) {
				conf := entry.(map[string]any)
				if conf["name"] != NativeDebugName {
					continue
				}
				found = true
				if conf["type"] != "lldb-dap" || conf["request"] != "attach" || conf["preLaunchTask"] != NativeDebugTask || conf["debugAdapterExecutable"] != filepath.Join(opts.Root, "bin", "blackburn") {
					t.Fatal(conf)
				}
				args := conf["debugAdapterArgs"].([]any)
				if args[0] != "debug" || args[1] != "--proxy" {
					t.Fatal(args)
				}
				if conf["sourceMap"].(map[string]any)[remote] != "${workspaceFolder}" {
					t.Fatal(conf)
				}
			}
			if !found || len(launch["configurations"].([]any)) != 2 {
				t.Fatal(launch)
			}
			tasksBytes, _ := os.ReadFile(filepath.Join(dir, ".vscode", "tasks.json"))
			if !strings.Contains(string(tasksBytes), NativeDebugTask) {
				t.Fatal(string(tasksBytes))
			}
			if e = GenerateProject(dir, opts); e != nil {
				t.Fatal(e)
			}
			again, _ := os.ReadFile(bspPath)
			if string(b) != string(again) {
				t.Fatal("BSP changed on regeneration")
			}
		})
	}
}
func TestNativeBuildServerValidation(t *testing.T) {
	for _, bad := range []string{"symlink", "directory", "invalid JSON", "invalid inputs"} {
		t.Run(bad, func(t *testing.T) {
			dir := t.TempDir()
			bsp := filepath.Join(dir, "buildServer.json")
			switch bad {
			case "symlink":
				target := filepath.Join(t.TempDir(), "user.json")
				os.WriteFile(target, []byte(`{}`), 0600)
				os.Symlink(target, bsp)
			case "directory":
				os.Mkdir(bsp, 0700)
			case "invalid JSON":
				os.WriteFile(bsp, []byte(`{bad`), 0600)
			case "invalid inputs":
				os.Mkdir(filepath.Join(dir, ".vscode"), 0700)
				os.WriteFile(filepath.Join(dir, ".vscode", "launch.json"), []byte(`{"inputs":{}}`), 0600)
			}
			if e := GenerateProject(dir, MultiOptions{Framework: "native"}); e == nil {
				t.Fatal("accepted", bad)
			}
			if _, e := os.Stat(filepath.Join(dir, ".vscode", "tasks.json")); !os.IsNotExist(e) {
				t.Fatal("partial write")
			}
			if bad == "invalid inputs" {
				if _, e := os.Stat(bsp); !os.IsNotExist(e) {
					t.Fatal("BSP written before validation")
				}
			}
		})
	}
	dir := t.TempDir()
	bsp := filepath.Join(dir, "buildServer.json")
	original := `{"name":"user-bsp"}`
	os.WriteFile(bsp, []byte(original), 0600)
	if e := GenerateProject(dir, MultiOptions{Framework: "ios-native"}); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(bsp + ".blackburn-backup")
	if e != nil || string(b) != original {
		t.Fatal(string(b), e)
	}
	if e = GenerateProject(dir, MultiOptions{Framework: "ios-native"}); e != nil {
		t.Fatal(e)
	}
	b, _ = os.ReadFile(bsp + ".blackburn-backup")
	if string(b) != original {
		t.Fatal("backup replaced")
	}
}
