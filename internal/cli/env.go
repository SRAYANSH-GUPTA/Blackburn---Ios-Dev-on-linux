package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var blackburnEnvKeys = map[string]bool{
	"BLACKBURN_ENV": true, "BLACKBURN_DATA_DIR": true, "BLACKBURN_VM": true,
	"BLACKBURN_RUNTIME": true, "BLACKBURN_RENDER_NODE": true, "BLACKBURN_CONTAINER_BIN": true,
	"BLACKBURN_CONTAINER": true, "BLACKBURN_SSH_HOST": true, "BLACKBURN_SIM_STATE_DIR": true,
}

// LoadEnv reads literal Blackburn settings; process environment values win.
func LoadEnv(env []string) ([]string, error) {
	values := map[string]string{}
	known := map[string]bool{}
	for _, item := range env {
		key, value, _ := strings.Cut(item, "=")
		values[key], known[key] = value, true
	}
	path := values["BLACKBURN_ENV"]
	if path == "" {
		home := values["HOME"]
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		configHome := values["XDG_CONFIG_HOME"]
		if !filepath.IsAbs(configHome) {
			configHome = filepath.Join(home, ".config")
		}
		path = filepath.Join(configHome, "blackburn", "env")
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return env, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	result := append([]string{}, env...)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || !blackburnEnvKeys[key] || known[key] {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && ((value[0] == '\'' && value[len(value)-1] == '\'') || (value[0] == '"' && value[len(value)-1] == '"')) {
			value = value[1 : len(value)-1]
		}
		if strings.ContainsAny(value, "$`\\;\n\r\x00") {
			return nil, fmt.Errorf("setting %s must be a literal; set it explicitly in the environment", key)
		}
		known[key] = true
		result = append(result, key+"="+value)
	}
	return result, scanner.Err()
}
