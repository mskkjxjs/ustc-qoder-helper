package main

import (
	"context"
	"debug/pe"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

var errDownload = errors.New("更新文件下载或校验失败，当前程序未更改")

// The URL is built from a validated stable tag and a fixed asset name. Never
// accept a URL, executable path, or command from release notes or the WebUI.
func stageUpdate(ctx context.Context, client *http.Client, info updateInfo, dir string) (string, error) {
	if !info.available() || !validFile(info.file) || info.Platform != "windows" ||
		slices.Compare(versionParts("v"+info.Latest), versionParts("v"+appVersion)) < 0 {
		return "", errDownload
	}
	url := releasesURL + "/download/v" + info.Latest + "/" + exeName
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", errDownload
	}
	res, err := client.Do(req)
	if err != nil {
		return "", errDownload
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > 0 && res.ContentLength != info.file.Size {
		return "", errDownload
	}
	f, err := os.CreateTemp(dir, ".qoder-helper-*.tmp")
	if err != nil {
		return "", errors.New("无法写入程序目录，请将 EXE 移到当前用户可写的目录或手动更新")
	}
	keep := false
	defer func() {
		f.Close()
		if !keep {
			os.Remove(f.Name())
		}
	}()
	n, err := io.Copy(f, io.LimitReader(res.Body, info.file.Size+1))
	if err != nil || n != info.file.Size || f.Sync() != nil {
		return "", errDownload
	}
	binary, err := pe.NewFile(f)
	if err != nil {
		return "", errDownload
	}
	header, ok := binary.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || binary.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || header.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
		return "", errDownload
	}
	if f.Close() != nil {
		return "", errDownload
	}
	sum, err := fileDigest(f.Name())
	if err != nil || sum != info.file.Digest {
		return "", errDownload
	}
	keep = true
	return f.Name(), nil
}

type updateResult struct {
	info updateInfo
	path string
	err  error
}

type trayUpdate struct {
	pending chan updateResult
	cancel  context.CancelFunc
	staged  updateResult
}

func (t *desktopTray) beginUpdate(hwnd win.HWND, info updateInfo) {
	if t.update.pending != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	pending := make(chan updateResult, 1)
	t.update.pending, t.update.cancel = pending, cancel
	label := "正在检查更新…"
	if info.available() {
		label = "正在下载并校验…"
	}
	t.updateLabel(label)
	go func() {
		var result updateResult
		if !info.available() {
			result.info, result.err = checkUpdate(ctx)
		} else {
			exe, err := os.Executable()
			result.info, result.err = info, err
			if err == nil {
				result.path, result.err = stageUpdate(ctx, releaseClient(), info, filepath.Dir(exe))
			}
		}
		pending <- result
		win.PostMessage(hwnd, wmUpdate, 0, 0)
	}()
}

func (t *desktopTray) updateLabel(label string) {
	item := win.MENUITEMINFO{CbSize: uint32(unsafe.Sizeof(win.MENUITEMINFO{})), FMask: win.MIIM_STRING, DwTypeData: windows.StringToUTF16Ptr(label)}
	win.SetMenuItemInfo(t.menu, menuUpdate, false, &item)
}

func (u *trayUpdate) stop() {
	if u.pending != nil {
		u.cancel()
		if r := <-u.pending; r.path != "" {
			os.Remove(r.path)
		}
	}
}

func (t *desktopTray) finishUpdate(hwnd win.HWND) {
	var result updateResult
	select {
	case result = <-t.update.pending:
	default:
		return
	}
	t.update.cancel()
	t.update.pending = nil
	t.updateLabel(updateMenuLabel)
	if result.err != nil {
		showDesktopError(result.err.Error())
		return
	}
	if result.path != "" {
		t.update.staged = result
		win.PostQuitMessage(0)
		return
	}
	info := result.info
	title := windows.StringToUTF16Ptr(appTitle + " · 检查更新")
	if !info.available() {
		msg := fmt.Sprintf("当前版本 %s 已是最新版本。", appVersion)
		if info.Status == "ahead" {
			msg = fmt.Sprintf("当前版本 %s 高于最新发布的 %s。", appVersion, info.Latest)
		}
		win.MessageBox(hwnd, windows.StringToUTF16Ptr(msg), title, win.MB_OK|win.MB_ICONINFORMATION)
		return
	}
	msg := fmt.Sprintf("发现新版本 %s（当前 %s）。", info.Latest, appVersion)
	if info.Status == "rebuild" {
		msg = "官网重新发布了 " + appVersion + "，文件与本机不同。"
	}
	msg += "\n\n立即下载、校验并重启助手？账号和配置会保留。"
	if win.MessageBox(hwnd, windows.StringToUTF16Ptr(msg), title, win.MB_YESNO|win.MB_ICONINFORMATION) == win.IDYES {
		t.beginUpdate(hwnd, info)
	}
}

const oldDigestEnv = "USTC_QODER_OLD_DIGEST"

// The tray and HTTP server release their handles before launching the new
// executable. Keep the original beside it until the replacement has started.
func installUpdate(exe string, staged updateResult, start func(string, string) error) error {
	sum, err := fileDigest(staged.path)
	if err != nil || sum != staged.info.file.Digest {
		return errDownload
	}
	old, err := fileDigest(exe)
	if err != nil {
		return err
	}
	id := strings.TrimPrefix(old, "sha256:")
	backup := exe + ".previous-" + id
	if err := windows.MoveFile(windows.StringToUTF16Ptr(exe), windows.StringToUTF16Ptr(backup)); err != nil {
		return errors.New("无法移动旧程序，请检查目录权限后重试")
	}
	if err = os.Rename(staged.path, exe); err == nil {
		err = start(exe, id)
	}
	if err == nil {
		return nil
	}
	if restore := os.Rename(backup, exe); restore != nil {
		return fmt.Errorf("无法恢复旧程序，备份保存在 %s", backup)
	}
	return errors.New("无法启动更新，已恢复原程序，请重新打开助手")
}

func launchUpdated(exe, id string) error {
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), oldDigestEnv+"="+id)
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

// An inherited digest, never a caller-supplied path, identifies the one
// backup left by a successful in-place update. Wait for the old image to exit.
func cleanupUpdate() {
	id := os.Getenv(oldDigestEnv)
	os.Unsetenv(oldDigestEnv)
	if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	backup := exe + ".previous-" + id
	go func() {
		sum, err := fileDigest(backup)
		if err != nil || sum != "sha256:"+id {
			return
		}
		for range 50 {
			if os.Remove(backup) == nil {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
	}()
}
