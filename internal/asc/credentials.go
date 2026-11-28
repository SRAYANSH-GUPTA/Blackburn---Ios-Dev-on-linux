package asc

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"blackburn/internal/config"
	"github.com/pelletier/go-toml/v2"
)

type Credentials struct {
	KeyID    string `toml:"key_id" json:"key_id"`
	IssuerID string `toml:"issuer_id" json:"issuer_id"`
	KeyPath  string `toml:"key_path" json:"key_path"`
	TeamID   string `toml:"team_id" json:"team_id"`
}

func DefaultCredsPath() string {
	if p := os.Getenv("BLACKBURN_ASC_CONFIG"); p != "" {
		return p
	}
	return filepath.Join(config.Base("XDG_CONFIG_HOME", ".config"), "blackburn", "asc.toml")
}
func LoadCreds(path string, env []string) (Credentials, error) {
	var c Credentials
	if path == "" {
		path = DefaultCredsPath()
	}
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return c, err
	}
	if len(b) > 0 {
		if err = toml.Unmarshal(b, &c); err != nil {
			return c, fmt.Errorf("invalid ASC credentials TOML")
		}
	}
	for _, s := range env {
		k, v, _ := strings.Cut(s, "=")
		switch k {
		case "ASC_KEY_ID":
			c.KeyID = v
		case "ASC_ISSUER_ID":
			c.IssuerID = v
		case "ASC_KEY_PATH":
			c.KeyPath = v
		case "APPLE_TEAM_ID":
			c.TeamID = v
		}
	}
	return c, nil
}
func readKey(c Credentials) ([]byte, error) {
	if strings.TrimSpace(c.KeyID) == "" || strings.TrimSpace(c.IssuerID) == "" {
		return nil, fmt.Errorf("ASC key ID and issuer ID are required")
	}
	f, err := os.Open(c.KeyPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil, fmt.Errorf("key must be a regular PKCS#8 file")
	}
	b, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 1<<20 {
		return nil, fmt.Errorf("key file too large")
	}
	if _, err = ParseP8PrivateKey(b); err != nil {
		return nil, err
	}
	return b, nil
}
func SaveCreds(path string, c Credentials) error {
	if _, err := readKey(c); err != nil {
		return err
	}
	if path == "" {
		path = DefaultCredsPath()
	}
	b, err := toml.Marshal(c)
	if err != nil {
		return err
	}
	return config.Atomic(path, b)
}
