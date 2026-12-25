package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	appVersion    = "0.6.2"
	repository    = "mskkjxjs/ustc-qoder-helper"
	githubAPI     = "https://api.github.com/repos/" + repository
	releasesURL   = "https://github.com/" + repository + "/releases"
	exeName       = "ustc-qoder-helper-windows-amd64.exe"
	maxUpdateSize = 64 << 20
)

// Populated by official container builds so a moved tag can be detected.
var buildRevision string
var releaseVersion = regexp.MustCompile(`^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)
var errUpdate = errors.New("暂时无法检查更新，请稍后重试或查看 GitHub 发布页")

type releaseFile struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
	State  string `json:"state"`
}

type releaseInfo struct {
	Tag        string        `json:"tag_name"`
	Notes      string        `json:"body"`
	Draft      bool          `json:"draft"`
	Prerelease bool          `json:"prerelease"`
	Assets     []releaseFile `json:"assets"`
}

type updateInfo struct {
	Current  string `json:"current"`
	Latest   string `json:"latest"`
	Platform string `json:"platform"`
	Status   string `json:"status"`
	Notes    string `json:"notes"`
	file     releaseFile
}

func (info updateInfo) available() bool { return info.Status == "new" || info.Status == "rebuild" }

func versionParts(tag string) []int {
	m := releaseVersion.FindStringSubmatch(tag)
	if m == nil {
		return nil
	}
	nums := make([]int, 3)
	for i, v := range m[1:] {
		nums[i], _ = strconv.Atoi(v)
	}
	return nums
}

func releaseClient() *http.Client {
	return &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) < 5 && req.URL.Scheme == "https" && req.URL.User == nil {
			switch req.URL.Host {
			case "github.com", "api.github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
				return nil
			}
		}
		return http.ErrUseLastResponse
	}}
}

func githubJSON(ctx context.Context, client *http.Client, path string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubAPI+path, nil)
	if err != nil {
		return errUpdate
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "USTC-Qoder-Helper/"+appVersion)
	res, err := client.Do(req)
	if err != nil {
		return errUpdate
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(target) != nil {
		return errUpdate
	}
	return nil
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func validFile(f releaseFile) bool {
	if f.Name != exeName || f.State != "uploaded" || f.Size <= 0 || f.Size > maxUpdateSize || !strings.HasPrefix(f.Digest, "sha256:") {
		return false
	}
	sum, err := hex.DecodeString(strings.TrimPrefix(f.Digest, "sha256:"))
	return err == nil && len(sum) == sha256.Size
}

// No account cookies, tokens, configurable feed or download URL. Windows
// compares the actual executable, containers compare their build revision.
func checkRelease(ctx context.Context, client *http.Client, platform, local string) (updateInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	info := updateInfo{Current: appVersion, Platform: platform, Status: "current"}
	var release releaseInfo
	if githubJSON(ctx, client, "/releases/latest", &release) != nil || release.Draft || release.Prerelease {
		return info, errUpdate
	}
	latest := versionParts(release.Tag)
	if latest == nil {
		return info, errUpdate
	}
	info.Latest = release.Tag[1:]
	info.Notes = boardClip(release.Notes, 6000)
	switch slices.Compare(latest, versionParts("v"+appVersion)) {
	case -1:
		info.Status = "ahead"
		return info, nil
	case 1:
		info.Status = "new"
	}
	if platform == "windows" {
		for _, f := range release.Assets {
			if f.Name != exeName {
				continue
			}
			if info.file.Name != "" || !validFile(f) {
				return info, errUpdate
			}
			info.file = f
		}
		if info.file.Name == "" {
			return info, errors.New("此版本的 Windows 文件尚未发布，请稍后再试")
		}
		if info.Latest == appVersion {
			sum, err := fileDigest(local)
			if err != nil {
				return info, errors.New("无法校验正在运行的程序")
			}
			if sum != info.file.Digest {
				info.Status = "rebuild"
			}
		}
	} else if info.Latest == appVersion {
		info.Status = "unverified"
		if fullSHA.MatchString(local) {
			var ref struct{ Object struct{ SHA, Type string } }
			if githubJSON(ctx, client, "/git/ref/tags/"+release.Tag, &ref) == nil && ref.Object.Type == "commit" && fullSHA.MatchString(ref.Object.SHA) {
				info.Status = "current"
				if ref.Object.SHA != local {
					info.Status = "rebuild"
				}
			}
		}
	}
	return info, nil
}

func checkUpdate(ctx context.Context) (updateInfo, error) {
	if runtime.GOOS == "windows" {
		path, err := os.Executable()
		if err != nil {
			return updateInfo{}, errUpdate
		}
		return checkRelease(ctx, releaseClient(), "windows", path)
	}
	return checkRelease(ctx, releaseClient(), "linux", buildRevision)
}

// The WebUI is read-only with respect to updates. Installation requires
// a local tray confirmation and is never triggered by an HTTP request.
func updateStatus(w http.ResponseWriter, r *http.Request) {
	if !fromUI(r) {
		fail(w, http.StatusForbidden, "请从同一站点操作")
		return
	}
	info, err := checkUpdate(r.Context())
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	reply(w, http.StatusOK, info)
}
