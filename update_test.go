package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseCheck(t *testing.T) {
	file := filepath.Join(t.TempDir(), "app.exe")
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := fileDigest(file)
	if err != nil {
		t.Fatal(err)
	}
	exe := releaseFile{exeName, hash, 8, "uploaded"}
	revision := strings.Repeat("a", 40)
	for _, tc := range []struct {
		tag, platform, want string
		changed             bool
	}{
		{"v" + appVersion, "windows", "current", false},
		{"v" + appVersion, "windows", "rebuild", true},
		{"v0.6.12", "windows", "new", false},
		{"v0.6.2", "windows", "ahead", true},
		{"v" + appVersion, "linux", "current", false},
		{"v" + appVersion, "linux", "rebuild", true},
		{"v1.0.0", "linux", "new", false},
		{"v0.7.0.1", "windows", "", false},
		{"v0.6.3-beta", "linux", "", false},
		{"v1.0.0/other", "windows", "", false},
	} {
		c := releaseClient()
		c.Transport = portalTransport(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Method != "GET" {
				t.Fatal("unexpected credentials or write")
			}
			switch r.URL.String() {
			case githubAPI + "/releases/latest":
				asset := exe
				if tc.changed {
					asset.Digest = "sha256:" + strings.Repeat("0", 64)
				}
				body, _ := json.Marshal(releaseInfo{Tag: tc.tag, Notes: "说明", Assets: []releaseFile{asset}})
				return campusReply(200, string(body)), nil
			case githubAPI + "/git/ref/tags/" + tc.tag:
				sha := revision
				if tc.changed {
					sha = strings.Repeat("b", 40)
				}
				return campusReply(200, `{"object":{"type":"commit","sha":"`+sha+`"}}`), nil
			}
			t.Fatal("unexpected request")
			return nil, nil
		})
		local := file
		if tc.platform == "linux" {
			local = revision
		}
		info, err := checkRelease(context.Background(), c, tc.platform, local)
		if (err != nil) != (tc.want == "") || err == nil && (info.Status != tc.want || info.Current != appVersion || info.Notes != "说明") {
			t.Errorf("release %s %s: %s %v", tc.platform, tc.tag, info.Status, err)
		}
	}
}

func TestUpdateRefusesInvalidSources(t *testing.T) {
	exe := releaseFile{exeName, "sha256:" + strings.Repeat("a", 64), 512, "uploaded"}
	for _, m := range []releaseInfo{
		{Tag: "v1.0.0", Draft: true, Assets: []releaseFile{exe}},
		{Tag: "v1.0.0", Prerelease: true, Assets: []releaseFile{exe}},
		{Tag: "v0.6.3"},
		{Tag: "v0.6.3", Assets: []releaseFile{exe, exe}},
		{Tag: "v0.6.3", Assets: []releaseFile{{exeName, "", 512, "uploaded"}}},
		{Tag: "v0.6.3", Assets: []releaseFile{{exeName, exe.Digest, maxUpdateSize + 1, "uploaded"}}},
	} {
		c := releaseClient()
		c.Transport = portalTransport(func(r *http.Request) (*http.Response, error) {
			data, _ := json.Marshal(m)
			return campusReply(200, string(data)), nil
		})
		if _, err := checkRelease(context.Background(), c, "windows", ""); err == nil {
			t.Fatal("accepted unsafe update")
		}
	}
	for _, url := range []string{"https://github.com.invalid/asset", "http://github.com/asset", "https://untrusted.invalid/asset"} {
		req, _ := http.NewRequest("GET", url, nil)
		if releaseClient().CheckRedirect(req, nil) == nil {
			t.Fatal("followed unsafe redirect")
		}
	}
}

func TestUpdateWebEndpointIsReadOnly(t *testing.T) {
	h := new(helper).handler()
	for _, tc := range []struct {
		method string
		status int
	}{{"GET", 403}, {"POST", 405}, {"PUT", 405}} {
		req := httptest.NewRequest(tc.method, "http://helper/api/update", nil)
		req.Header.Set("Origin", "https://other.invalid")
		req.Header.Set("X-Qoder-UI", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("%s got %d", tc.method, w.Code)
		}
	}
}
