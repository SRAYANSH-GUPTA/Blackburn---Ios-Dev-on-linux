package asc

import (
	"bytes"
	"context"
	"crypto/md5"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

type BetaGroup struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	IsInternalGroup bool   `json:"isInternalGroup"`
}
type AppStoreVersion struct {
	ID            string `json:"id"`
	VersionString string `json:"versionString"`
	AppStoreState string `json:"appStoreState"`
	Platform      string `json:"platform"`
	ReleaseType   string `json:"releaseType"`
}
type MetadataPatch struct {
	Description     string `json:"description"`
	Keywords        string `json:"keywords"`
	WhatsNew        string `json:"whatsNew"`
	PromotionalText string `json:"promotionalText"`
	SupportURL      string `json:"supportUrl"`
	MarketingURL    string `json:"marketingUrl"`
}
type VersionLocalization struct {
	ID              string `json:"id"`
	Locale          string `json:"locale"`
	Description     string `json:"description"`
	Keywords        string `json:"keywords"`
	WhatsNew        string `json:"whatsNew"`
	PromotionalText string `json:"promotionalText"`
	SupportURL      string `json:"supportUrl"`
	MarketingURL    string `json:"marketingUrl"`
}
type ScreenshotInfo struct {
	ID          string `json:"id"`
	FileName    string `json:"fileName"`
	AssetState  string `json:"assetState"`
	DisplayType string `json:"displayType"`
	FileSize    int64  `json:"fileSize"`
	Checksum    string `json:"checksum"`
}
type ReviewSubmission struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	Platform string `json:"platform"`
}

type releaseResource[T any] struct {
	ID         string `json:"id"`
	Attributes T      `json:"attributes"`
}

func (c *Client) ListBetaGroups(ctx context.Context, appID string) ([]BetaGroup, error) {
	if appID == "" {
		return nil, fmt.Errorf("app ID is required")
	}
	var doc struct {
		Data []releaseResource[BetaGroup] `json:"data"`
	}
	err := c.request(ctx, "GET", "/apps/"+url.PathEscape(appID)+"/betaGroups?limit=200", nil, &doc)
	groups := make([]BetaGroup, 0, len(doc.Data))
	for _, r := range doc.Data {
		g := r.Attributes
		g.ID = r.ID
		groups = append(groups, g)
	}
	return groups, err
}

func (c *Client) AddBuildToBetaGroup(ctx context.Context, groupID, buildID string) error {
	if groupID == "" || buildID == "" {
		return fmt.Errorf("group ID and build ID are required")
	}
	return c.request(ctx, "POST", "/betaGroups/"+url.PathEscape(groupID)+"/relationships/builds", map[string]any{"data": []map[string]string{{"type": "builds", "id": buildID}}}, nil)
}

func (c *Client) CreateAppStoreVersion(ctx context.Context, appID, versionString, releaseType string) (AppStoreVersion, error) {
	if appID == "" || versionString == "" {
		return AppStoreVersion{}, fmt.Errorf("app ID and version string are required")
	}
	switch releaseType {
	case "":
		releaseType = "AFTER_APPROVAL"
	case "MANUAL", "AFTER_APPROVAL", "SCHEDULED":
	default:
		return AppStoreVersion{}, fmt.Errorf("invalid release type %q", releaseType)
	}
	var doc struct {
		Data releaseResource[AppStoreVersion] `json:"data"`
	}
	err := c.request(ctx, "POST", "/appStoreVersions", map[string]any{"data": map[string]any{"type": "appStoreVersions", "attributes": map[string]string{"platform": "IOS", "versionString": versionString, "releaseType": releaseType}, "relationships": map[string]any{"app": relation("apps", appID)}}}, &doc)
	v := doc.Data.Attributes
	v.ID = doc.Data.ID
	return v, err
}

func (c *Client) AttachBuildToVersion(ctx context.Context, versionID, buildID string) error {
	if versionID == "" || buildID == "" {
		return fmt.Errorf("version ID and build ID are required")
	}
	return c.request(ctx, "PATCH", "/appStoreVersions/"+url.PathEscape(versionID)+"/relationships/build", relation("builds", buildID), nil)
}

func (c *Client) UpdateVersionLocalization(ctx context.Context, versionID, locale string, patch MetadataPatch) (VersionLocalization, error) {
	if versionID == "" || locale == "" {
		return VersionLocalization{}, fmt.Errorf("version ID and locale are required")
	}
	var list struct {
		Data []releaseResource[VersionLocalization] `json:"data"`
	}
	if err := c.request(ctx, "GET", "/appStoreVersions/"+url.PathEscape(versionID)+"/appStoreVersionLocalizations?limit=200", nil, &list); err != nil {
		return VersionLocalization{}, err
	}
	attributes := map[string]string{}
	for k, v := range map[string]string{"description": patch.Description, "keywords": patch.Keywords, "whatsNew": patch.WhatsNew, "promotionalText": patch.PromotionalText, "supportUrl": patch.SupportURL, "marketingUrl": patch.MarketingURL} {
		if v != "" {
			attributes[k] = v
		}
	}
	data := map[string]any{"type": "appStoreVersionLocalizations", "attributes": attributes}
	method, path := "POST", "/appStoreVersionLocalizations"
	for _, r := range list.Data {
		if r.Attributes.Locale == locale {
			method = "PATCH"
			path += "/" + url.PathEscape(r.ID)
			data["id"] = r.ID
			break
		}
	}
	if method == "POST" {
		attributes["locale"] = locale
		data["relationships"] = map[string]any{"appStoreVersion": relation("appStoreVersions", versionID)}
	}
	var doc struct {
		Data releaseResource[VersionLocalization] `json:"data"`
	}
	err := c.request(ctx, method, path, map[string]any{"data": data}, &doc)
	loc := doc.Data.Attributes
	loc.ID = doc.Data.ID
	return loc, err
}

func (c *Client) UploadScreenshot(ctx context.Context, localizationID, displayType, pngPath string) (ScreenshotInfo, error) {
	if localizationID == "" || displayType == "" {
		return ScreenshotInfo{}, fmt.Errorf("localization ID and display type are required")
	}
	f, err := os.Open(pngPath)
	if err != nil {
		return ScreenshotInfo{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ScreenshotInfo{}, err
	}
	if !st.Mode().IsRegular() {
		return ScreenshotInfo{}, fmt.Errorf("screenshot must be a regular PNG file")
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return ScreenshotInfo{}, err
	}
	if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		return ScreenshotInfo{}, fmt.Errorf("screenshot must have a PNG signature")
	}
	var sets struct {
		Data []releaseResource[struct {
			DisplayType string `json:"screenshotDisplayType"`
		}] `json:"data"`
	}
	if err = c.request(ctx, "GET", "/appStoreVersionLocalizations/"+url.PathEscape(localizationID)+"/appScreenshotSets?limit=200", nil, &sets); err != nil {
		return ScreenshotInfo{}, err
	}
	setID := ""
	for _, s := range sets.Data {
		if s.Attributes.DisplayType == displayType {
			setID = s.ID
			break
		}
	}
	if setID == "" {
		var doc struct {
			Data resource `json:"data"`
		}
		err = c.request(ctx, "POST", "/appScreenshotSets", map[string]any{"data": map[string]any{"type": "appScreenshotSets", "attributes": map[string]string{"screenshotDisplayType": displayType}, "relationships": map[string]any{"appStoreVersionLocalization": relation("appStoreVersionLocalizations", localizationID)}}}, &doc)
		if err != nil {
			return ScreenshotInfo{}, err
		}
		setID = doc.Data.ID
	}
	if setID == "" {
		return ScreenshotInfo{}, fmt.Errorf("screenshot set response has no ID")
	}
	var reserved struct {
		Data releaseResource[struct {
			UploadOperations []struct {
				Method         string `json:"method"`
				URL            string `json:"url"`
				Length         int64  `json:"length"`
				Offset         int64  `json:"offset"`
				RequestHeaders []struct {
					Name  string `json:"name"`
					Value string `json:"value"`
				} `json:"requestHeaders"`
			} `json:"uploadOperations"`
		}] `json:"data"`
	}
	err = c.request(ctx, "POST", "/appScreenshots", map[string]any{"data": map[string]any{"type": "appScreenshots", "attributes": map[string]any{"fileName": filepath.Base(pngPath), "fileSize": len(data)}, "relationships": map[string]any{"appScreenshotSet": relation("appScreenshotSets", setID)}}}, &reserved)
	if err != nil {
		return ScreenshotInfo{}, err
	}
	if reserved.Data.ID == "" || len(reserved.Data.Attributes.UploadOperations) == 0 {
		return ScreenshotInfo{}, fmt.Errorf("screenshot reservation missing ID or upload operations")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	for _, op := range reserved.Data.Attributes.UploadOperations {
		if op.Offset < 0 || op.Length <= 0 || op.Offset > int64(len(data)) || op.Length > int64(len(data))-op.Offset {
			return ScreenshotInfo{}, fmt.Errorf("invalid screenshot upload chunk range")
		}
		req, e := http.NewRequestWithContext(ctx, op.Method, op.URL, bytes.NewReader(data[op.Offset:op.Offset+op.Length]))
		if e != nil {
			return ScreenshotInfo{}, e
		}
		for _, h := range op.RequestHeaders {
			req.Header.Set(h.Name, h.Value)
		}
		resp, e := client.Do(req)
		if e != nil {
			return ScreenshotInfo{}, e
		}
		_, e = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return ScreenshotInfo{}, fmt.Errorf("screenshot chunk upload HTTP %d", resp.StatusCode)
		}
		if e != nil {
			return ScreenshotInfo{}, e
		}
	}
	checksum := fmt.Sprintf("%x", md5.Sum(data))
	var committed struct {
		Data releaseResource[struct {
			FileName           string `json:"fileName"`
			FileSize           int64  `json:"fileSize"`
			SourceFileChecksum string `json:"sourceFileChecksum"`
			AssetDeliveryState struct {
				State string `json:"state"`
			} `json:"assetDeliveryState"`
		}] `json:"data"`
	}
	err = c.request(ctx, "PATCH", "/appScreenshots/"+url.PathEscape(reserved.Data.ID), map[string]any{"data": map[string]any{"type": "appScreenshots", "id": reserved.Data.ID, "attributes": map[string]any{"uploaded": true, "sourceFileChecksum": checksum}}}, &committed)
	a := committed.Data.Attributes
	return ScreenshotInfo{ID: committed.Data.ID, FileName: a.FileName, FileSize: a.FileSize, AssetState: a.AssetDeliveryState.State, DisplayType: displayType, Checksum: a.SourceFileChecksum}, err
}

func (c *Client) SubmitForAppReview(ctx context.Context, appID, versionID string) (ReviewSubmission, error) {
	if appID == "" || versionID == "" {
		return ReviewSubmission{}, fmt.Errorf("app ID and version ID are required")
	}
	var doc struct {
		Data releaseResource[ReviewSubmission] `json:"data"`
	}
	err := c.request(ctx, "POST", "/reviewSubmissions", map[string]any{"data": map[string]any{"type": "reviewSubmissions", "attributes": map[string]string{"platform": "IOS"}, "relationships": map[string]any{"app": relation("apps", appID)}}}, &doc)
	if err != nil {
		return ReviewSubmission{}, err
	}
	id := doc.Data.ID
	if id == "" {
		return ReviewSubmission{}, fmt.Errorf("review submission response has no ID")
	}
	err = c.request(ctx, "POST", "/reviewSubmissionItems", map[string]any{"data": map[string]any{"type": "reviewSubmissionItems", "relationships": map[string]any{"reviewSubmission": relation("reviewSubmissions", id), "appStoreVersion": relation("appStoreVersions", versionID)}}}, nil)
	if err != nil {
		return ReviewSubmission{}, err
	}
	err = c.request(ctx, "PATCH", "/reviewSubmissions/"+url.PathEscape(id), map[string]any{"data": map[string]any{"type": "reviewSubmissions", "id": id, "attributes": map[string]bool{"submitted": true}}}, &doc)
	submission := doc.Data.Attributes
	submission.ID = doc.Data.ID
	return submission, err
}
