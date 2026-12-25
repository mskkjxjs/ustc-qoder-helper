package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func updateFixture(body []byte) updateInfo {
	return updateInfo{Current: appVersion, Latest: appVersion, Platform: "windows", Status: "rebuild",
		file: releaseFile{exeName, fmt.Sprintf("sha256:%x", sha256.Sum256(body)), int64(len(body)), "uploaded"}}
}

func TestStageUpdate(t *testing.T) {
	dir := t.TempDir()
	c := releaseClient()
	body := []byte("not an executable")
	c.Transport = portalTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != releasesURL+"/download/v"+appVersion+"/"+exeName {
			t.Fatal("incorrect source")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: -1}, nil
	})
	for _, bad := range [][]byte{body, body[:3], bytes.Repeat([]byte("x"), len(body))} {
		if _, err := stageUpdate(context.Background(), c, updateFixture(bad), dir); err == nil {
			t.Fatal("unsafe download accepted")
		}
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatal("partial download left behind")
	}
	if exe := os.Getenv("QODER_TEST_EXE"); exe != "" {
		var err error
		body, err = os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		info := updateFixture(body)
		path, err := stageUpdate(context.Background(), c, info, dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Log("verified staged Windows release")
		if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := installUpdate(filepath.Join(dir, "app.exe"), updateResult{info: info, path: path}, nil); !errors.Is(err, errDownload) {
			t.Fatal("accepted changed file")
		}
	}
}

func TestFailedUpdateRestoresOriginal(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "original.exe")
	stage := filepath.Join(dir, "stage")
	if err := os.WriteFile(exe, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stage, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	r := updateResult{info: updateFixture([]byte("new")), path: stage}
	called := false
	err := installUpdate(exe, r, func(path, id string) error { called = true; return errors.New("cannot launch") })
	data, readErr := os.ReadFile(exe)
	if !called || err == nil || readErr != nil || string(data) != "old" {
		t.Fatalf("rollback failed: %v %v", err, readErr)
	}
}

// Exercise Windows file locking inside a disposable copy of the running Go
// test executable. Neither process uses the user's account directory.
func TestReplaceRunningApp(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const key = "QODER_REPLACE_TEST"
	switch os.Getenv(key) {
	case "after":
		id := os.Getenv(oldDigestEnv)
		if len(id) != 64 {
			t.Fatal("missing previous image digest")
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(path), "ready"), []byte("ok"), 0600); err != nil {
			t.Fatal(err)
		}
	case "before":
		stage := path + ".temp"
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(stage, body, 0700); err != nil {
			t.Fatal(err)
		}
		staged := updateResult{info: updateFixture(body), path: stage}
		err = installUpdate(path, staged, func(exe, id string) error {
			cmd := exec.Command(exe, "-test.run=^TestReplaceRunningApp$")
			cmd.Env = append(os.Environ(), key+"=after", oldDigestEnv+"="+id)
			return cmd.Run()
		})
		if err != nil {
			t.Fatal(err)
		}
	default:
		dir := t.TempDir()
		exe := filepath.Join(dir, "测试 路径.exe")
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exe, body, 0700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestReplaceRunningApp$")
		cmd.Env = append(os.Environ(), key+"=before")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("replacement in use failed: %v %s", err, strings.TrimSpace(string(out)))
		}
		if data, err := os.ReadFile(filepath.Join(dir, "ready")); err != nil || string(data) != "ok" {
			t.Fatal("replacement did not start")
		}
	}
}
