package projectext

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Raw fields preserve catalog metadata such as plural variations and extraction state.
type StringCatalog struct {
	SourceLanguage string                                `json:"sourceLanguage"`
	Strings        map[string]map[string]json.RawMessage `json:"strings"`
	Version        string                                `json:"version"`
	Extra          map[string]json.RawMessage            `json:"-"`
}

func (c StringCatalog) MarshalJSON() ([]byte, error) {
	m := map[string]any{}
	for k, v := range c.Extra {
		m[k] = v
	}
	m["sourceLanguage"] = c.SourceLanguage
	m["strings"] = c.Strings
	m["version"] = c.Version
	return json.Marshal(m)
}
func (c *StringCatalog) UnmarshalJSON(b []byte) error {
	type fields struct {
		SourceLanguage string                                `json:"sourceLanguage"`
		Strings        map[string]map[string]json.RawMessage `json:"strings"`
		Version        string                                `json:"version"`
	}
	var f fields
	if e := json.Unmarshal(b, &f); e != nil {
		return e
	}
	var extra map[string]json.RawMessage
	if e := json.Unmarshal(b, &extra); e != nil {
		return e
	}
	for _, k := range []string{"sourceLanguage", "strings", "version"} {
		delete(extra, k)
	}
	*c = StringCatalog{f.SourceLanguage, f.Strings, f.Version, extra}
	return nil
}

type L10nAuditReport struct {
	SourceLanguage string
	MissingKeys    map[string][]string
	OK             bool
}

func catalogPath(dir string) string {
	return filepath.Join(rootDir(dir), "Resources", "Localizable.xcstrings")
}
func InitCatalog(dir, sourceLang string) (string, error) {
	if strings.TrimSpace(sourceLang) == "" {
		sourceLang = "en"
	}
	path := catalogPath(dir)
	if _, e := os.Stat(path); e == nil {
		_, e = ListEntries(dir)
		return path, e
	} else if !os.IsNotExist(e) {
		return "", e
	}
	c := StringCatalog{SourceLanguage: sourceLang, Strings: map[string]map[string]json.RawMessage{}, Version: "1.0"}
	return path, writeJSON(path, c)
}
func ListEntries(dir string) (StringCatalog, error) {
	var c StringCatalog
	b, e := os.ReadFile(catalogPath(dir))
	if e != nil {
		return c, e
	}
	if e = json.Unmarshal(b, &c); e != nil {
		return c, e
	}
	if c.SourceLanguage == "" || c.Strings == nil {
		return c, fmt.Errorf("invalid string catalog")
	}
	return c, nil
}
func SetEntry(dir, key, locale, value, comment string) error {
	if key == "" || strings.TrimSpace(locale) == "" {
		return fmt.Errorf("key and locale are required")
	}
	if _, e := InitCatalog(dir, "en"); e != nil {
		return e
	}
	c, e := ListEntries(dir)
	if e != nil {
		return e
	}
	entry := c.Strings[key]
	if entry == nil {
		entry = map[string]json.RawMessage{}
		c.Strings[key] = entry
	}
	locales := map[string]map[string]json.RawMessage{}
	if raw, ok := entry["localizations"]; ok {
		if e = json.Unmarshal(raw, &locales); e != nil {
			return e
		}
		if locales == nil {
			locales = map[string]map[string]json.RawMessage{}
		}
	}
	if locales[locale] == nil {
		locales[locale] = map[string]json.RawMessage{}
	}
	unit := map[string]json.RawMessage{}
	if raw, ok := locales[locale]["stringUnit"]; ok {
		if e = json.Unmarshal(raw, &unit); e != nil {
			return e
		}
		if unit == nil {
			unit = map[string]json.RawMessage{}
		}
	}
	unit["state"], _ = json.Marshal("translated")
	unit["value"], _ = json.Marshal(value)
	locales[locale]["stringUnit"], _ = json.Marshal(unit)
	entry["localizations"], _ = json.Marshal(locales)
	if comment != "" {
		entry["comment"], _ = json.Marshal(comment)
	}
	return writeJSON(catalogPath(dir), c)
}
func AuditLocales(dir string, requiredLocales []string) (L10nAuditReport, error) {
	c, e := ListEntries(dir)
	r := L10nAuditReport{SourceLanguage: c.SourceLanguage, MissingKeys: map[string][]string{}, OK: true}
	if e != nil {
		return r, e
	}
	for _, locale := range requiredLocales {
		r.MissingKeys[locale] = []string{}
		for key, entry := range c.Strings {
			var ls map[string]map[string]json.RawMessage
			if raw := entry["localizations"]; raw != nil {
				if e = json.Unmarshal(raw, &ls); e != nil {
					return r, e
				}
			}
			var unit map[string]json.RawMessage
			if raw := ls[locale]["stringUnit"]; raw != nil {
				if e = json.Unmarshal(raw, &unit); e != nil {
					return r, e
				}
			}
			_, present := unit["value"]
			if !present {
				r.MissingKeys[locale] = append(r.MissingKeys[locale], key)
				r.OK = false
			}
		}
		sort.Strings(r.MissingKeys[locale])
	}
	return r, nil
}
