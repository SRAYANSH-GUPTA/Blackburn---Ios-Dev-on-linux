package projectext

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

type StoreKitProduct struct{ ProductID, DisplayName, Description, Type, Price string }

func stableUUID(s string) string {
	h := sha256.Sum256([]byte(s))
	h[6] = (h[6] & 15) | 80
	h[8] = (h[8] & 63) | 128
	return fmt.Sprintf("%X-%X-%X-%X-%X", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}
func InitStoreKit(dir, name string, products []StoreKitProduct) (string, error) {
	if name == "" {
		name = "BlackburnProducts"
	}
	name = strings.TrimSuffix(name, ".storekit")
	if e := safeName(name); e != nil {
		return "", e
	}
	regular := []any{}
	groups := []any{}
	seen := map[string]bool{}
	for _, p := range products {
		if p.ProductID == "" || seen[p.ProductID] {
			return "", fmt.Errorf("product IDs must be nonempty and unique")
		}
		seen[p.ProductID] = true
		if !validPrice(p.Price) {
			return "", fmt.Errorf("invalid price %q", p.Price)
		}
		typ := ""
		switch p.Type {
		case "consumable":
			typ = "Consumable"
		case "non-consumable":
			typ = "NonConsumable"
		case "auto-renewable":
			typ = "RecurringSubscription"
		default:
			return "", fmt.Errorf("unsupported product type %q", p.Type)
		}
		localizations := []any{map[string]string{"locale": "en_US", "displayName": p.DisplayName, "description": p.Description}}
		product := map[string]any{"productID": p.ProductID, "referenceName": p.DisplayName, "type": typ, "displayPrice": p.Price, "internalID": stableUUID(p.ProductID), "localizations": localizations, "familyShareable": false}
		if p.Type == "auto-renewable" {
			group := stableUUID(p.ProductID + "/group")
			product["subscriptionGroupID"] = group
			product["recurringSubscriptionPeriod"] = "P1M"
			product["groupNumber"] = 1
			product["adHocOffers"] = []any{}
			product["codeOffers"] = []any{}
			product["introductoryOffer"] = nil
			groupLocalizations := []any{map[string]string{"locale": "en_US", "name": p.DisplayName, "description": p.Description}}
			groups = append(groups, map[string]any{"id": group, "name": p.DisplayName, "localizations": groupLocalizations, "subscriptions": []any{product}})
		} else {
			regular = append(regular, product)
		}
	}
	path := filepath.Join(rootDir(dir), "Resources", name+".storekit")
	return path, writeJSON(path, map[string]any{"identifier": stableUUID(name), "products": regular, "subscriptionGroups": groups, "nonRenewingSubscriptions": []any{}, "settings": map[string]any{"_storefront": "USA", "_locale": "en_US", "_failTransactionsEnabled": false}, "version": map[string]int{"major": 3, "minor": 0}})
}
func validPrice(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	v, e := strconv.ParseFloat(s, 64)
	return e == nil && v >= 0
}
