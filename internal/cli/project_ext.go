package cli

import (
	"blackburn/internal/projectext"
	"encoding/json"
	"flag"
	"os"
	"strings"
)

func (a *App) projectExt(args []string) error {
	if len(args) < 2 {
		return fail("INVALID_ARGUMENT", "missing project subcommand", 2)
	}
	op, sub := args[0], args[1]
	allowed := map[string]string{"target": " add ", "asset": " color image list ", "l10n": " init set list audit ", "storekit": " init ", "compliance": " audit generate-privacy "}
	if !strings.Contains(allowed[op], " "+sub+" ") {
		return fail("INVALID_ARGUMENT", "unknown project subcommand", 2)
	}
	dir, name, light, dark, one, two, three, lang, key, locale, value, comment, locales, products := ".", "", "", "", "", "", "", "en", "", "", "", "", "", ""
	asJSON, preserve := false, false
	target := projectext.TargetOptions{}
	f, err := pipelineParse("project "+op+" "+sub, args[2:], func(f *flag.FlagSet) {
		f.StringVar(&dir, "dir", dir, "project")
		f.BoolVar(&asJSON, "json", false, "JSON output")
		switch op + " " + sub {
		case "target add":
			f.StringVar(&target.Kind, "kind", "", "target kind")
			f.StringVar(&target.Name, "name", "", "name")
			f.StringVar(&target.BundleID, "bundle-id", "", "bundle ID")
			f.StringVar(&target.AppGroup, "app-group", "", "app group")
		case "asset color":
			f.StringVar(&name, "name", "", "name")
			f.StringVar(&light, "light", "", "light hex")
			f.StringVar(&dark, "dark", "", "dark hex")
		case "asset image":
			f.StringVar(&name, "name", "", "name")
			f.StringVar(&one, "1x", "", "1x image")
			f.StringVar(&two, "2x", "", "2x image")
			f.StringVar(&three, "3x", "", "3x image")
			f.BoolVar(&preserve, "preserve-vector", false, "preserve vector")
		case "l10n init":
			f.StringVar(&lang, "source-lang", "en", "source language")
		case "l10n set":
			f.StringVar(&key, "key", "", "key")
			f.StringVar(&locale, "locale", "", "locale")
			f.StringVar(&value, "value", "", "value")
			f.StringVar(&comment, "comment", "", "comment")
		case "l10n audit":
			f.StringVar(&locales, "locales", "", "required locales")
		case "storekit init":
			f.StringVar(&name, "name", "", "name")
			f.StringVar(&products, "products", "", "JSON product array or JSON file")
		}
	})
	if err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fail("INVALID_ARGUMENT", "unexpected project arguments", 2)
	}
	var v any
	switch op + " " + sub {
	case "target add":
		v, err = projectext.AddTarget(dir, target)
	case "asset color":
		v, err = projectext.AddColorSet(dir, name, light, dark)
	case "asset image":
		scales := map[string]string{}
		for k, p := range map[string]string{"1x": one, "2x": two, "3x": three} {
			if p != "" {
				scales[k] = p
			}
		}
		v, err = projectext.AddImageSet(dir, name, scales, preserve)
	case "asset list":
		v, err = projectext.ListAssets(dir)
	case "l10n init":
		v, err = projectext.InitCatalog(dir, lang)
	case "l10n set":
		err = projectext.SetEntry(dir, key, locale, value, comment)
		v = map[string]any{"key": key, "locale": locale}
	case "l10n list":
		v, err = projectext.ListEntries(dir)
	case "l10n audit":
		v, err = projectext.AuditLocales(dir, commaList(locales))
	case "storekit init":
		pp := []projectext.StoreKitProduct{}
		if products != "" {
			b := []byte(products)
			if !strings.HasPrefix(strings.TrimSpace(products), "[") {
				b, err = os.ReadFile(products)
				if err != nil {
					return err
				}
			}
			if err = json.Unmarshal(b, &pp); err != nil {
				return fail("INVALID_ARGUMENT", err.Error(), 2)
			}
		}
		v, err = projectext.InitStoreKit(dir, name, pp)
	case "compliance audit":
		v, err = projectext.AuditCompliance(dir)
	case "compliance generate-privacy":
		report, e := projectext.AuditCompliance(dir)
		if e != nil {
			return e
		}
		v, err = projectext.GeneratePrivacyManifest(dir, report)
	}
	if err != nil {
		return fail("INVALID_ARGUMENT", err.Error(), 2)
	}
	return a.pipelineResult(v, nil, asJSON)
}
