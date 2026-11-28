package asc

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type releaseStep struct {
	method, path, body, response string
	status                       int
	chunk                        []byte
}
type releaseTransport func(*http.Request) (*http.Response, error)

func (f releaseTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func releaseClient(t *testing.T, steps []releaseStep) *Client {
	t.Helper()
	creds, key := testKey(t)
	next := 0
	t.Cleanup(func() {
		if next != len(steps) {
			t.Errorf("performed %d requests, want %d", next, len(steps))
		}
	})
	return &Client{BaseURL: "https://asc.test", Creds: creds, HTTP: &http.Client{Transport: releaseTransport(func(r *http.Request) (*http.Response, error) {
		t.Helper()
		if next >= len(steps) {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
		step := steps[next]
		next++
		if r.Method != step.method || r.URL.RequestURI() != step.path {
			t.Fatalf("request %d: %s %s, want %s %s", next, r.Method, r.URL, step.method, step.path)
		}
		if r.URL.Host == "asc.test" {
			token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			parts := strings.Split(token, ".")
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || len(parts) != 3 {
				t.Fatal("missing bearer JWT")
			}
			header, err := base64.RawURLEncoding.DecodeString(parts[0])
			if err != nil {
				t.Fatal(err)
			}
			var h map[string]string
			if err = json.Unmarshal(header, &h); err != nil {
				t.Fatal(err)
			}
			if h["alg"] != "ES256" || h["kid"] != creds.KeyID || h["typ"] != "JWT" {
				t.Fatal(h)
			}
			sig, err := base64.RawURLEncoding.DecodeString(parts[2])
			if err != nil || len(sig) != 64 {
				t.Fatalf("bad signature: %v", err)
			}
			hash := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
			if !ecdsa.Verify(&key.PublicKey, hash[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
				t.Fatal("invalid JWT signature")
			}
		} else {
			if r.Header.Get("Authorization") != "" {
				t.Fatal("JWT leaked to upload host")
			}
			if r.Header.Get("X-Upload-Token") != "signed-token" || r.Header.Get("Content-Type") != "image/png" {
				t.Fatal("missing chunk headers", r.Header)
			}
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if step.chunk != nil {
			if !bytes.Equal(body, step.chunk) {
				t.Fatalf("chunk %q, want %q", body, step.chunk)
			}
			if r.ContentLength != int64(len(step.chunk)) {
				t.Fatalf("content length %d", r.ContentLength)
			}
		} else if step.body != "" {
			var got, want any
			if err = json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal([]byte(step.body), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("body %s, want %s", body, step.body)
			}
		} else if len(body) != 0 {
			t.Fatalf("unexpected body %s", body)
		}
		status := step.status
		if status == 0 {
			status = 200
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(step.response)), Request: r}, nil
	})}}
}

func TestReleaseBetaGroups(t *testing.T) {
	c := releaseClient(t, []releaseStep{
		{method: "GET", path: "/apps/app/betaGroups?limit=200", response: `{"data":[{"id":"group","attributes":{"name":"Internal","isInternalGroup":true}}]}`},
		{method: "POST", path: "/betaGroups/group/relationships/builds", body: `{"data":[{"type":"builds","id":"build"}]}`, status: 204},
	})
	groups, err := c.ListBetaGroups(context.Background(), "app")
	if err != nil || !reflect.DeepEqual(groups, []BetaGroup{{ID: "group", Name: "Internal", IsInternalGroup: true}}) {
		t.Fatal(groups, err)
	}
	if err = c.AddBuildToBetaGroup(context.Background(), "group", "build"); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseVersion(t *testing.T) {
	for _, releaseType := range []string{"", "MANUAL", "AFTER_APPROVAL", "SCHEDULED"} {
		t.Run("type="+releaseType, func(t *testing.T) {
			wantType := releaseType
			if wantType == "" {
				wantType = "AFTER_APPROVAL"
			}
			response := fmt.Sprintf(`{"data":{"id":"version","attributes":{"versionString":"1.2","appStoreState":"PREPARE_FOR_SUBMISSION","platform":"IOS","releaseType":%q}}}`, wantType)
			c := releaseClient(t, []releaseStep{
				{method: "POST", path: "/appStoreVersions", body: fmt.Sprintf(`{"data":{"type":"appStoreVersions","attributes":{"platform":"IOS","versionString":"1.2","releaseType":%q},"relationships":{"app":{"data":{"type":"apps","id":"app"}}}}}`, wantType), response: response},
				{method: "PATCH", path: "/appStoreVersions/version/relationships/build", body: `{"data":{"type":"builds","id":"build"}}`, status: 204},
			})
			v, err := c.CreateAppStoreVersion(context.Background(), "app", "1.2", releaseType)
			if err != nil || v != (AppStoreVersion{ID: "version", VersionString: "1.2", AppStoreState: "PREPARE_FOR_SUBMISSION", Platform: "IOS", ReleaseType: wantType}) {
				t.Fatal(v, err)
			}
			if err = c.AttachBuildToVersion(context.Background(), v.ID, "build"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReleaseLocalization(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing=%t", existing), func(t *testing.T) {
			list := `{"data":[{"id":"other","attributes":{"locale":"fr-FR"}}]}`
			method, path := "POST", "/appStoreVersionLocalizations"
			body := `{"data":{"type":"appStoreVersionLocalizations","attributes":{"locale":"en-US","description":"Description","keywords":"one,two","whatsNew":"New","promotionalText":"Promo","supportUrl":"https://support.test","marketingUrl":"https://marketing.test"},"relationships":{"appStoreVersion":{"data":{"type":"appStoreVersions","id":"version"}}}}}`
			patch := MetadataPatch{Description: "Description", Keywords: "one,two", WhatsNew: "New", PromotionalText: "Promo", SupportURL: "https://support.test", MarketingURL: "https://marketing.test"}
			if existing {
				list = `{"data":[{"id":"other","attributes":{"locale":"fr-FR"}},{"id":"locale","attributes":{"locale":"en-US"}}]}`
				method, path = "PATCH", "/appStoreVersionLocalizations/locale"
				patch = MetadataPatch{Description: "Description"}
				body = `{"data":{"type":"appStoreVersionLocalizations","id":"locale","attributes":{"description":"Description"}}}`
			}
			c := releaseClient(t, []releaseStep{
				{method: "GET", path: "/appStoreVersions/version/appStoreVersionLocalizations?limit=200", response: list},
				{method: method, path: path, body: body, response: `{"data":{"id":"locale","attributes":{"locale":"en-US","description":"Description","keywords":"one,two","whatsNew":"New","promotionalText":"Promo","supportUrl":"https://support.test","marketingUrl":"https://marketing.test"}}}`},
			})
			loc, err := c.UpdateVersionLocalization(context.Background(), "version", "en-US", patch)
			want := VersionLocalization{ID: "locale", Locale: "en-US", Description: "Description", Keywords: "one,two", WhatsNew: "New", PromotionalText: "Promo", SupportURL: "https://support.test", MarketingURL: "https://marketing.test"}
			if err != nil || loc != want {
				t.Fatal(loc, err)
			}
		})
	}
}

func screenshotFixture(t *testing.T) (string, []byte) {
	t.Helper()
	data := []byte("\x89PNG\r\n\x1a\nfixture-payload")
	path := filepath.Join(t.TempDir(), "screen.png")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path, data
}

func TestReleaseScreenshot(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing-set=%t", existing), func(t *testing.T) {
			path, data := screenshotFixture(t)
			checksum := fmt.Sprintf("%x", md5.Sum(data))
			list := `{"data":[]}`
			if existing {
				list = `{"data":[{"id":"other","attributes":{"screenshotDisplayType":"OTHER"}},{"id":"set","attributes":{"screenshotDisplayType":"APP_IPHONE_67"}}]}`
			}
			steps := []releaseStep{{method: "GET", path: "/appStoreVersionLocalizations/locale/appScreenshotSets?limit=200", response: list}}
			if !existing {
				steps = append(steps, releaseStep{method: "POST", path: "/appScreenshotSets", body: `{"data":{"type":"appScreenshotSets","attributes":{"screenshotDisplayType":"APP_IPHONE_67"},"relationships":{"appStoreVersionLocalization":{"data":{"type":"appStoreVersionLocalizations","id":"locale"}}}}}`, response: `{"data":{"id":"set"}}`})
			}
			steps = append(steps,
				releaseStep{method: "POST", path: "/appScreenshots", body: fmt.Sprintf(`{"data":{"type":"appScreenshots","attributes":{"fileName":"screen.png","fileSize":%d},"relationships":{"appScreenshotSet":{"data":{"type":"appScreenshotSets","id":"set"}}}}}`, len(data)), response: fmt.Sprintf(`{"data":{"id":"shot","attributes":{"uploadOperations":[{"method":"PUT","url":"https://upload.test/first","length":8,"offset":0,"requestHeaders":[{"name":"X-Upload-Token","value":"signed-token"},{"name":"Content-Type","value":"image/png"}]},{"method":"PUT","url":"https://upload.test/second","length":%d,"offset":8,"requestHeaders":[{"name":"X-Upload-Token","value":"signed-token"},{"name":"Content-Type","value":"image/png"}]}]}}}`, len(data)-8)},
				releaseStep{method: "PUT", path: "/first", chunk: data[:8], status: 204},
				releaseStep{method: "PUT", path: "/second", chunk: data[8:], status: 204},
				releaseStep{method: "PATCH", path: "/appScreenshots/shot", body: fmt.Sprintf(`{"data":{"type":"appScreenshots","id":"shot","attributes":{"uploaded":true,"sourceFileChecksum":%q}}}`, checksum), response: fmt.Sprintf(`{"data":{"id":"shot","attributes":{"fileName":"screen.png","fileSize":%d,"sourceFileChecksum":%q,"assetDeliveryState":{"state":"UPLOAD_COMPLETE"}}}}`, len(data), checksum)},
			)
			c := releaseClient(t, steps)
			shot, err := c.UploadScreenshot(context.Background(), "locale", "APP_IPHONE_67", path)
			want := ScreenshotInfo{ID: "shot", FileName: "screen.png", FileSize: int64(len(data)), AssetState: "UPLOAD_COMPLETE", DisplayType: "APP_IPHONE_67", Checksum: checksum}
			if err != nil || shot != want {
				t.Fatal(shot, err)
			}
		})
	}
}

func TestReleaseReview(t *testing.T) {
	c := releaseClient(t, []releaseStep{
		{method: "POST", path: "/reviewSubmissions", body: `{"data":{"type":"reviewSubmissions","attributes":{"platform":"IOS"},"relationships":{"app":{"data":{"type":"apps","id":"app"}}}}}`, response: `{"data":{"id":"review","attributes":{"state":"READY_FOR_REVIEW","platform":"IOS"}}}`},
		{method: "POST", path: "/reviewSubmissionItems", body: `{"data":{"type":"reviewSubmissionItems","relationships":{"reviewSubmission":{"data":{"type":"reviewSubmissions","id":"review"}},"appStoreVersion":{"data":{"type":"appStoreVersions","id":"version"}}}}}`, status: 201, response: `{"data":{"id":"item"}}`},
		{method: "PATCH", path: "/reviewSubmissions/review", body: `{"data":{"type":"reviewSubmissions","id":"review","attributes":{"submitted":true}}}`, response: `{"data":{"id":"review","attributes":{"state":"WAITING_FOR_REVIEW","platform":"IOS"}}}`},
	})
	review, err := c.SubmitForAppReview(context.Background(), "app", "version")
	if err != nil || review != (ReviewSubmission{ID: "review", State: "WAITING_FOR_REVIEW", Platform: "IOS"}) {
		t.Fatal(review, err)
	}
}

func TestReleaseValidation(t *testing.T) {
	c := releaseClient(t, nil)
	ctx := context.Background()
	for _, args := range [][3]string{{"", "1", ""}, {"app", "", ""}, {"app", "1", "INVALID"}} {
		if _, err := c.CreateAppStoreVersion(ctx, args[0], args[1], args[2]); err == nil {
			t.Fatal("invalid version accepted", args)
		}
	}
	if _, err := c.ListBetaGroups(ctx, ""); err == nil {
		t.Fatal("empty app accepted")
	}
	if err := c.AddBuildToBetaGroup(ctx, "", "build"); err == nil {
		t.Fatal("empty group accepted")
	}
	if err := c.AttachBuildToVersion(ctx, "version", ""); err == nil {
		t.Fatal("empty build accepted")
	}
	if _, err := c.UpdateVersionLocalization(ctx, "version", "", MetadataPatch{}); err == nil {
		t.Fatal("empty locale accepted")
	}
	if _, err := c.SubmitForAppReview(ctx, "app", ""); err == nil {
		t.Fatal("empty version accepted")
	}
	path := filepath.Join(t.TempDir(), "invalid.png")
	if err := os.WriteFile(path, []byte("not PNG"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, t.TempDir(), path + "missing"} {
		if _, err := c.UploadScreenshot(ctx, "locale", "display", p); err == nil {
			t.Fatal("invalid screenshot accepted", p)
		}
	}
	if _, err := c.UploadScreenshot(ctx, "", "display", path); err == nil {
		t.Fatal("empty localization accepted")
	}
	if _, err := c.UploadScreenshot(ctx, "locale", "", path); err == nil {
		t.Fatal("empty display accepted")
	}
}

func TestReleaseScreenshotUploadFailure(t *testing.T) {
	for _, tt := range []struct {
		name           string
		offset, length int64
		status         int
	}{
		{"negative offset", -1, 8, 0}, {"negative length", 0, -1, 0}, {"past end", 0, 999, 0}, {"overflow", 1, 1<<63 - 1, 0}, {"upload rejected", 0, 8, 403},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path, data := screenshotFixture(t)
			steps := []releaseStep{
				{method: "GET", path: "/appStoreVersionLocalizations/locale/appScreenshotSets?limit=200", response: `{"data":[{"id":"set","attributes":{"screenshotDisplayType":"display"}}]}`},
				{method: "POST", path: "/appScreenshots", body: fmt.Sprintf(`{"data":{"type":"appScreenshots","attributes":{"fileName":"screen.png","fileSize":%d},"relationships":{"appScreenshotSet":{"data":{"type":"appScreenshotSets","id":"set"}}}}}`, len(data)), response: fmt.Sprintf(`{"data":{"id":"shot","attributes":{"uploadOperations":[{"method":"PUT","url":"https://upload.test/chunk","offset":%d,"length":%d,"requestHeaders":[{"name":"X-Upload-Token","value":"signed-token"},{"name":"Content-Type","value":"image/png"}]}]}}}`, tt.offset, tt.length)},
			}
			if tt.status != 0 {
				steps = append(steps, releaseStep{method: "PUT", path: "/chunk", chunk: data[:8], status: tt.status})
			}
			c := releaseClient(t, steps)
			if _, err := c.UploadScreenshot(context.Background(), "locale", "display", path); err == nil {
				t.Fatal("invalid upload accepted")
			}
		})
	}
}
