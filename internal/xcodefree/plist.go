// Package xcodefree manages native iOS projects without the Xcode GUI.
package xcodefree

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"blackburn/internal/config"
)

var ErrBinaryPlist = errors.New("binary plist is unsupported; convert to XML1 first")

type PlistEntry struct {
	Key   string
	Value any
}

// Plist keeps dictionary entries in their original order, including nested dictionaries.
type Plist []PlistEntry

func ReadPlist(path string) (Plist, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	return parsePlist(b)
}
func parsePlist(b []byte) (Plist, error) {
	if bytes.HasPrefix(b, []byte("bplist00")) {
		return nil, ErrBinaryPlist
	}
	d := xml.NewDecoder(bytes.NewReader(b))
	t, e := nextElement(d)
	if e != nil {
		return nil, e
	}
	if t.Name.Local != "plist" {
		return nil, fmt.Errorf("expected plist root")
	}
	t, e = nextElement(d)
	if e != nil {
		return nil, e
	}
	v, e := readValue(d, t)
	if e != nil {
		return nil, e
	}
	p, ok := v.(Plist)
	if !ok {
		return nil, fmt.Errorf("plist root must be a dictionary")
	}
	for {
		t, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		switch x := t.(type) {
		case xml.EndElement:
			if x.Name.Local != "plist" {
				return nil, fmt.Errorf("unexpected closing element")
			}
		case xml.CharData:
			if strings.TrimSpace(string(x)) != "" {
				return nil, fmt.Errorf("unexpected plist text")
			}
		default:
			return nil, fmt.Errorf("unexpected content after dictionary")
		}
	}
	return p, nil
}
func nextElement(d *xml.Decoder) (xml.StartElement, error) {
	for {
		t, e := d.Token()
		if e != nil {
			return xml.StartElement{}, e
		}
		switch x := t.(type) {
		case xml.StartElement:
			return x, nil
		case xml.CharData:
			if strings.TrimSpace(string(x)) != "" {
				return xml.StartElement{}, fmt.Errorf("unexpected text")
			}
		case xml.EndElement:
			return xml.StartElement{}, fmt.Errorf("unexpected closing %s", x.Name.Local)
		}
	}
}
func readValue(d *xml.Decoder, s xml.StartElement) (any, error) {
	switch s.Name.Local {
	case "dict":
		p := Plist{}
		seen := map[string]bool{}
		for {
			t, e := d.Token()
			if e != nil {
				return nil, e
			}
			switch x := t.(type) {
			case xml.EndElement:
				if x.Name != s.Name {
					return nil, fmt.Errorf("invalid dictionary")
				}
				return p, nil
			case xml.CharData:
				if strings.TrimSpace(string(x)) != "" {
					return nil, fmt.Errorf("unexpected dictionary text")
				}
			case xml.StartElement:
				if x.Name.Local != "key" {
					return nil, fmt.Errorf("expected dictionary key")
				}
				var k string
				if e = d.DecodeElement(&k, &x); e != nil {
					return nil, e
				}
				if seen[k] {
					return nil, fmt.Errorf("duplicate key %q", k)
				}
				seen[k] = true
				vstart, e := nextElement(d)
				if e != nil {
					return nil, e
				}
				v, e := readValue(d, vstart)
				if e != nil {
					return nil, e
				}
				p = append(p, PlistEntry{k, v})
			}
		}
	case "array":
		a := []any{}
		for {
			t, e := d.Token()
			if e != nil {
				return nil, e
			}
			switch x := t.(type) {
			case xml.EndElement:
				return a, nil
			case xml.CharData:
				if strings.TrimSpace(string(x)) != "" {
					return nil, fmt.Errorf("unexpected array text")
				}
			case xml.StartElement:
				v, e := readValue(d, x)
				if e != nil {
					return nil, e
				}
				a = append(a, v)
			}
		}
	case "string", "integer", "real", "true", "false", "data", "date":
		var v string
		if e := d.DecodeElement(&v, &s); e != nil {
			return nil, e
		}
		switch s.Name.Local {
		case "string":
			return v, nil
		case "integer":
			return strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		case "real":
			return strconv.ParseFloat(strings.TrimSpace(v), 64)
		case "true", "false":
			if strings.TrimSpace(v) != "" {
				return nil, fmt.Errorf("boolean must be empty")
			}
			return s.Name.Local == "true", nil
		case "data":
			return base64.StdEncoding.DecodeString(strings.Join(strings.Fields(v), ""))
		case "date":
			return time.Parse(time.RFC3339, strings.TrimSpace(v))
		}
	}
	return nil, fmt.Errorf("unsupported plist element %s", s.Name.Local)
}
func WritePlist(path string, p Plist) error {
	var b bytes.Buffer
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n")
	e := xml.NewEncoder(&b)
	e.Indent("", "  ")
	root := xml.StartElement{Name: xml.Name{Local: "plist"}, Attr: []xml.Attr{{Name: xml.Name{Local: "version"}, Value: "1.0"}}}
	if err := e.EncodeToken(root); err != nil {
		return err
	}
	if err := writeValue(e, p); err != nil {
		return err
	}
	if err := e.EncodeToken(root.End()); err != nil {
		return err
	}
	if err := e.Flush(); err != nil {
		return err
	}
	b.WriteByte('\n')
	return config.Atomic(path, b.Bytes())
}
func writeValue(e *xml.Encoder, v any) error {
	tag := ""
	var text string
	switch x := v.(type) {
	case Plist:
		s := xml.StartElement{Name: xml.Name{Local: "dict"}}
		if err := e.EncodeToken(s); err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, kv := range x {
			if seen[kv.Key] {
				return fmt.Errorf("duplicate key %q", kv.Key)
			}
			seen[kv.Key] = true
			if err := e.EncodeElement(kv.Key, xml.StartElement{Name: xml.Name{Local: "key"}}); err != nil {
				return err
			}
			if err := writeValue(e, kv.Value); err != nil {
				return err
			}
		}
		return e.EncodeToken(s.End())
	case []string:
		a := make([]any, len(x))
		for i, s := range x {
			a[i] = s
		}
		return writeValue(e, a)
	case []any:
		s := xml.StartElement{Name: xml.Name{Local: "array"}}
		if err := e.EncodeToken(s); err != nil {
			return err
		}
		for _, v := range x {
			if err := writeValue(e, v); err != nil {
				return err
			}
		}
		return e.EncodeToken(s.End())
	case string:
		tag = "string"
		text = x
	case bool:
		tag = strconv.FormatBool(x)
	case int:
		tag = "integer"
		text = strconv.Itoa(x)
	case int64:
		tag = "integer"
		text = strconv.FormatInt(x, 10)
	case float64:
		tag = "real"
		text = strconv.FormatFloat(x, 'g', -1, 64)
	case []byte:
		tag = "data"
		text = base64.StdEncoding.EncodeToString(x)
	case time.Time:
		tag = "date"
		text = x.UTC().Format(time.RFC3339)
	default:
		return fmt.Errorf("unsupported plist value %T", v)
	}
	return e.EncodeElement(text, xml.StartElement{Name: xml.Name{Local: tag}})
}
func plistValue(p Plist, k string) any {
	for _, v := range p {
		if v.Key == k {
			return v.Value
		}
	}
	return nil
}
func GetString(p Plist, k string) string { v, _ := plistValue(p, k).(string); return v }
func GetBool(p Plist, k string) bool     { v, _ := plistValue(p, k).(bool); return v }
func GetStringSlice(p Plist, k string) []string {
	switch v := plistValue(p, k).(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		a := []string{}
		for _, x := range v {
			if s, ok := x.(string); ok {
				a = append(a, s)
			}
		}
		return a
	}
	return nil
}
func SetValue(p *Plist, k string, v any) {
	for i := range *p {
		if (*p)[i].Key == k {
			(*p)[i].Value = v
			return
		}
	}
	*p = append(*p, PlistEntry{k, v})
}
func DeleteKey(p *Plist, k string) {
	for i := range *p {
		if (*p)[i].Key == k {
			*p = append((*p)[:i], (*p)[i+1:]...)
			return
		}
	}
}
func EnsureStringInArray(p *Plist, k, v string) {
	a := GetStringSlice(*p, k)
	for _, s := range a {
		if s == v {
			return
		}
	}
	SetValue(p, k, append(a, v))
}
func RemoveStringInArray(p *Plist, k, v string) {
	a := GetStringSlice(*p, k)
	out := []string{}
	for _, s := range a {
		if s != v {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		DeleteKey(p, k)
	} else {
		SetValue(p, k, out)
	}
}
