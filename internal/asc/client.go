package asc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	BaseURL string
	HTTP    *http.Client
	Creds   Credentials
	Now     func() time.Time
}
type AppSummary struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	BundleID string `json:"bundle_id"`
}
type BundleIDInfo struct {
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
	Name       string `json:"name"`
	Platform   string `json:"platform"`
}
type BuildInfo struct {
	ID              string `json:"id"`
	Version         string `json:"version"`
	BuildNumber     string `json:"build_number"`
	ProcessingState string `json:"processing_state"`
}
type APIError struct {
	StatusCode int `json:"status_code"`
	Errors     []struct {
		Status string `json:"status"`
		Code   string `json:"code"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
	} `json:"errors"`
}

func (e *APIError) Error() string {
	if len(e.Errors) > 0 {
		return fmt.Sprintf("App Store Connect HTTP %d: %s: %s", e.StatusCode, e.Errors[0].Title, e.Errors[0].Detail)
	}
	return fmt.Sprintf("App Store Connect HTTP %d", e.StatusCode)
}

type resource struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Attributes struct {
		Name            string `json:"name"`
		BundleID        string `json:"bundleId"`
		Identifier      string `json:"identifier"`
		Platform        string `json:"platform"`
		Version         string `json:"version"`
		ProcessingState string `json:"processingState"`
		Locale          string `json:"locale"`
	} `json:"attributes"`
}

func (c *Client) request(ctx context.Context, method, path string, body, out any) error {
	keyBytes, err := readKey(c.Creds)
	if err != nil {
		return err
	}
	key, err := ParseP8PrivateKey(keyBytes)
	if err != nil {
		return err
	}
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	jwt, err := SignJWT(c.Creds.KeyID, c.Creds.IssuerID, key, now)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if body != nil {
		if err = json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	base := c.BaseURL
	if base == "" {
		base = "https://api.appstoreconnect.apple.com/v1"
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		e := &APIError{StatusCode: resp.StatusCode}
		_ = json.Unmarshal(b, e)
		e.StatusCode = resp.StatusCode
		return e
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}
func (c *Client) VerifyAuth(ctx context.Context) ([]AppSummary, error) {
	var doc struct {
		Data []resource `json:"data"`
	}
	err := c.request(ctx, "GET", "/apps?limit=10", nil, &doc)
	apps := make([]AppSummary, 0, len(doc.Data))
	for _, v := range doc.Data {
		apps = append(apps, AppSummary{v.ID, v.Attributes.Name, v.Attributes.BundleID})
	}
	return apps, err
}
func (c *Client) ListBundleIDs(ctx context.Context) ([]BundleIDInfo, error) {
	var doc struct {
		Data []resource `json:"data"`
	}
	err := c.request(ctx, "GET", "/bundleIds?limit=100", nil, &doc)
	result := make([]BundleIDInfo, 0, len(doc.Data))
	for _, v := range doc.Data {
		result = append(result, bundle(v))
	}
	return result, err
}
func bundle(r resource) BundleIDInfo {
	return BundleIDInfo{r.ID, r.Attributes.Identifier, r.Attributes.Name, r.Attributes.Platform}
}
func (c *Client) RegisterBundleID(ctx context.Context, identifier, name string) (BundleIDInfo, error) {
	if strings.TrimSpace(identifier) == "" || strings.TrimSpace(name) == "" {
		return BundleIDInfo{}, fmt.Errorf("identifier and name are required")
	}
	var doc struct {
		Data resource `json:"data"`
	}
	err := c.request(ctx, "POST", "/bundleIds", map[string]any{"data": map[string]any{"type": "bundleIds", "attributes": map[string]string{"identifier": identifier, "name": name, "platform": "IOS"}}}, &doc)
	return bundle(doc.Data), err
}
func (c *Client) ListBuilds(ctx context.Context, appID, version, buildNumber string) ([]BuildInfo, error) {
	if appID == "" {
		return nil, fmt.Errorf("app ID is required")
	}
	q := url.Values{"filter[app]": {appID}, "limit": {"100"}, "sort": {"-uploadedDate"}}
	if version != "" {
		q.Set("filter[preReleaseVersion.version]", version)
	}
	if buildNumber != "" {
		q.Set("filter[version]", buildNumber)
	}
	var doc struct {
		Data []resource `json:"data"`
	}
	err := c.request(ctx, "GET", "/builds?"+q.Encode(), nil, &doc)
	result := make([]BuildInfo, 0, len(doc.Data))
	for _, v := range doc.Data {
		result = append(result, BuildInfo{v.ID, v.Attributes.Version, v.Attributes.Version, v.Attributes.ProcessingState})
	}
	return result, err
}
func (c *Client) WaitForBuildValid(ctx context.Context, appID, buildNumber string, pollInterval time.Duration) (BuildInfo, error) {
	if buildNumber == "" {
		return BuildInfo{}, fmt.Errorf("build number is required")
	}
	if pollInterval <= 0 {
		pollInterval = 15 * time.Second
	}
	for {
		builds, err := c.ListBuilds(ctx, appID, "", buildNumber)
		if err != nil {
			return BuildInfo{}, err
		}
		for _, b := range builds {
			switch b.ProcessingState {
			case "VALID":
				return b, nil
			case "FAILED", "INVALID":
				return b, fmt.Errorf("build %s processing %s", b.ID, b.ProcessingState)
			}
		}
		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return BuildInfo{}, ctx.Err()
		case <-timer.C:
		}
	}
}
func relation(kind, id string) map[string]any {
	return map[string]any{"data": map[string]string{"type": kind, "id": id}}
}
func (c *Client) SetBetaWhatsNew(ctx context.Context, buildID, locale, notes string) error {
	if buildID == "" || locale == "" {
		return fmt.Errorf("build ID and locale are required")
	}
	q := url.Values{"filter[build]": {buildID}, "filter[locale]": {locale}, "limit": {"200"}}
	var doc struct {
		Data []resource `json:"data"`
	}
	if err := c.request(ctx, "GET", "/betaBuildLocalizations?"+q.Encode(), nil, &doc); err != nil {
		return err
	}
	data := map[string]any{"type": "betaBuildLocalizations", "attributes": map[string]string{"whatsNew": notes}}
	method, path := "POST", "/betaBuildLocalizations"
	if len(doc.Data) > 0 {
		method = "PATCH"
		path += "/" + url.PathEscape(doc.Data[0].ID)
		data["id"] = doc.Data[0].ID
	} else {
		data["attributes"].(map[string]string)["locale"] = locale
		data["relationships"] = map[string]any{"build": relation("builds", buildID)}
	}
	return c.request(ctx, method, path, map[string]any{"data": data}, nil)
}
func (c *Client) SubmitBetaReview(ctx context.Context, buildID string) error {
	if buildID == "" {
		return fmt.Errorf("build ID is required")
	}
	return c.request(ctx, "POST", "/betaAppReviewSubmissions", map[string]any{"data": map[string]any{"type": "betaAppReviewSubmissions", "relationships": map[string]any{"build": relation("builds", buildID)}}}, nil)
}
