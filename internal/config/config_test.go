package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestModesAndAliases(t *testing.T) {
	for input, want := range map[string]string{"agent": "headless", "local": "studio", "remote": "hybrid", "direct": "direct"} {
		got, e := Normalize(input)
		if e != nil || got != want {
			t.Fatalf("%s: %s %v", input, got, e)
		}
	}
	for _, s := range []string{"", "HEADLESS", "stream", "unknown", "../studio"} {
		if _, e := Normalize(s); e == nil {
			t.Errorf("accepted %q", s)
		}
	}
}
func TestPresetAllocations(t *testing.T) {
	c := Defaults()
	if c.Runtime != "host" || c.VMName != "mac" || c.DataDir != "" || c.Endpoints["local"] != (Endpoint{"blackburn", "blackburn", "x86_64"}) {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	for name, want := range map[string][2]int{"headless": {5120, 4}, "studio": {8192, 8}, "hybrid": {0, 0}, "direct": {2048, 2}} {
		p := c.Profiles[name]
		if p.Memory != want[0] || p.CPUs != want[1] {
			t.Fatal(name, p)
		}
	}
}

func TestEndpointKindsAndLegacyProvider(t *testing.T) {
	for _, provider := range []string{"blackburn", "macbox"} {
		ep := Endpoint{Provider: provider}
		if !ep.IsLocalVM() || !ep.IsMacHost() {
			t.Errorf("%s should be a local VM host", provider)
		}
	}
	if ep := (Endpoint{Provider: "remote-mac"}); ep.IsLocalVM() || !ep.IsMacHost() {
		t.Fatalf("remote Mac classification: %+v", ep)
	}
	if (Endpoint{Provider: "direct-ios"}).IsMacHost() {
		t.Fatal("direct iOS classified as Mac host")
	}
	c := Defaults()
	if err := Set(&c, "endpoints.local.provider", "macbox"); err != nil || c.Endpoints["local"].Provider != "blackburn" {
		t.Fatalf("Set legacy provider: %+v %v", c.Endpoints["local"], err)
	}
	path := filepath.Join(t.TempDir(), "legacy.toml")
	if err := os.WriteFile(path, []byte("[endpoints.local]\nprovider='macbox'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil || loaded.Endpoints["local"].Provider != "blackburn" {
		t.Fatalf("Load legacy provider: %+v %v", loaded.Endpoints["local"], err)
	}
}

func TestRuntimeVMAndDataDirValidation(t *testing.T) {
	for _, tt := range []struct {
		runtime, vm, data string
		valid             bool
	}{
		{"host", "mac", "", true}, {"container", "my-vm_2", "/tmp/blackburn", true},
		{"", "", "", true}, {"podman", "mac", "", false}, {"host", "../mac", "", false},
		{"host", "mac", "relative", false}, {"host", "mac", "/tmp/a\n", false},
	} {
		c := Defaults()
		c.Runtime, c.VMName, c.DataDir = tt.runtime, tt.vm, tt.data
		err := c.Validate()
		if (err == nil) != tt.valid {
			t.Errorf("runtime=%q vm=%q data=%q: %v", tt.runtime, tt.vm, tt.data, err)
		}
		if tt.valid && c.Runtime == "" {
			t.Error("empty runtime did not normalize to host")
		}
	}
}
func TestRoundTripAndPartialOverride(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	c := Defaults()
	c.Mode = "studio"
	if e := Save(p, c); e != nil {
		t.Fatal(e)
	}
	got, e := Load(p)
	if e != nil || !reflect.DeepEqual(c, got) {
		t.Fatal(got, e)
	}
	if e = os.WriteFile(p, []byte("[profiles.headless]\nguest_memory_mib = 4096\n"), 0600); e != nil {
		t.Fatal(e)
	}
	got, e = Load(p)
	if e != nil || got.Profiles["headless"].Memory != 4096 || got.Profiles["headless"].CPUs != 4 {
		t.Fatal(got, e)
	}
	info, _ := os.Stat(p)
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
}
func TestPrecedence(t *testing.T) {
	c := Defaults()
	c.Mode = "headless"
	got, m, e := Effective(c, "studio", []string{"BLACKBURN_MODE=agent", "BLACKBURN_PROFILES_STUDIO_VCPUS=7", "BLACKBURN_GUEST_MEMORY_MIB=9216"})
	if e != nil || m != "studio" || got.Profiles[m].CPUs != 7 || got.Profiles[m].Memory != 9216 {
		t.Fatal(got, m, e)
	}
	if c.Profiles["studio"].CPUs != 8 {
		t.Fatal("mutated saved config")
	}
}

func TestRuntimeEnvironmentOverrides(t *testing.T) {
	c, _, err := Effective(Defaults(), "", []string{"BLACKBURN_RUNTIME=container", "BLACKBURN_VM=work_vm", "BLACKBURN_DATA_DIR=/srv/blackburn"})
	if err != nil || c.Runtime != "container" || c.VMName != "work_vm" || c.DataDir != "/srv/blackburn" {
		t.Fatalf("overrides: %+v %v", c, err)
	}
	for _, env := range [][]string{{"BLACKBURN_RUNTIME=podman"}, {"BLACKBURN_VM=../mac"}, {"BLACKBURN_DATA_DIR=relative"}} {
		if _, _, err := Effective(Defaults(), "", env); err == nil {
			t.Errorf("accepted %v", env)
		}
	}
}
func TestInvalidConfiguration(t *testing.T) {
	for _, body := range []string{"schema_version=2", "[profiles.headless]\npresentation='browser-desktop'", "[profiles.headless]\npresentation='remote-stream'", "[profiles.headless]\npresentation='provider'", "[profiles.headless]\nguest_memory_mib=999999999", "[profiles.headless]\npresentation='typo'", "[profiles.headless]\nreims_window=true", "default_mode='wat'", "unknown=true", "[profiles.agent]\nvcpus=4", "[profiles.headless]\nvcpus=0", "[profiles.headless]\nreims_window='maybe'", "[profiles.hybrid]\nguest_memory_mib=5120", "[endpoints.local]\nssh_alias='-bad'", "[endpoints.local]\narchitecture='mips'", "[profiles.headless]\nendpoint='missing'"} {
		t.Run(strings.ReplaceAll(body, "\n", " "), func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "c.toml")
			_ = os.WriteFile(p, []byte(body), 0600)
			if _, e := Load(p); e == nil {
				t.Fatal("accepted", body)
			}
		})
	}
}
func TestInvalidEnvironment(t *testing.T) {
	for _, env := range []string{"BLACKBURN_MODE=bad", "BLACKBURN_VCPUS=zero", "BLACKBURN_PROFILES_HEADLESS_TYPO=1"} {
		if _, _, e := Effective(Defaults(), "", []string{env}); e == nil {
			t.Fatal(env)
		}
	}
}
func TestMissingConfigUsesDefaults(t *testing.T) {
	c, e := Load(filepath.Join(t.TempDir(), "missing"))
	if e != nil || !reflect.DeepEqual(c, Defaults()) {
		t.Fatal(c, e)
	}
}
func TestAtomicInvalidWritePreservesConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	c := Defaults()
	_ = Save(path, c)
	before, _ := os.ReadFile(path)
	c.Mode = "bad"
	if e := Save(path, c); e == nil {
		t.Fatal("accepted invalid config")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("changed config")
	}
}

func TestHardwareConfigurationValidation(t *testing.T) {
	for _, tt := range []struct {
		key, value string
		valid      bool
	}{{"cpu_set", "0-11", true}, {"cpu_set", "2,4,8", true}, {"cpu_set", "", true}, {"cpu_set", "4-1", false}, {"cpu_set", "$(id)", false}, {"shader_cache_max_size", "2G", true}, {"shader_cache_max_size", "", true}, {"shader_cache_max_size", "bogus", false}} {
		c := Defaults()
		e := Set(&c, tt.key, tt.value)
		if e == nil {
			e = c.Validate()
		}
		if (e == nil) != tt.valid {
			t.Fatal(tt, e)
		}
	}
}
