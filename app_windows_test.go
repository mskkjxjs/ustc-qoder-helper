package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

func TestDesktopDataDir(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("DATA_DIR", "")
	if dir, err := desktopDataDir(); err != nil || dir != filepath.Join(root, "USTC-Qoder-Helper", "data") {
		t.Fatalf("unexpected default directory %s, %v", dir, err)
	}
	t.Setenv("DATA_DIR", root)
	if dir, err := desktopDataDir(); err != nil || dir != root {
		t.Fatalf("DATA_DIR ignored: %s, %v", dir, err)
	}
}

func TestDesktopPortInUse(t *testing.T) {
	first, err := desktopListener()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := desktopListener()
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if first.Addr().String() == second.Addr().String() || !second.Addr().(*net.TCPAddr).IP.IsLoopback() {
		t.Fatal("fallback must listen on a different local port")
	}
}

func TestTrayOpenDashboard(t *testing.T) {
	for _, event := range []uintptr{win.WM_LBUTTONUP, win.NIN_SELECT, win.NIN_KEYSELECT} {
		calls := 0
		tray := desktopTray{url: "http://" + localAddr + "/", launch: func(url string) error {
			if url != "http://127.0.0.1:52426/" {
				t.Fatalf("unexpected link %q", url)
			}
			calls++
			return nil
		}}
		tray.windowProc(0, wmTray, 0, win.WM_MOUSEMOVE)
		if calls != 0 {
			t.Fatal("opened browser on hover")
		}
		tray.windowProc(0, wmTray, 0, 1<<16|event)
		tray.windowProc(0, wmTray, 0, 1<<16|win.NIN_SELECT)
		if calls != 1 {
			t.Fatalf("event %d opened %d tabs", event, calls)
		}
	}
}

// Run explicitly on a Windows desktop with Explorer and no running helper.
func TestWindowsTrayLifecycle(t *testing.T) {
	if os.Getenv("QODER_TEST_TRAY") != "1" {
		t.Skip("requires a desktop session")
	}
	class := windows.StringToUTF16Ptr(trayClass)
	if win.FindWindow(class, nil) != 0 {
		t.Fatal("another helper is already running")
	}
	check, err := net.Listen("tcp4", localAddr)
	if err != nil {
		t.Skip("tray lifecycle test needs the default port")
	}
	check.Close()
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	t.Setenv("ENCRYPTION_KEY", "")
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	done := make(chan struct{})
	opened := make(chan string, 2)
	var runErr error
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		runErr = runDesktop(ctx, func(url string) error {
			opened <- url
			return nil
		})
	}()
	defer func() {
		cancel()
		<-done
		if runErr != nil {
			t.Error(runErr)
		}
		if win.FindWindow(class, nil) != 0 {
			t.Error("tray window survived shutdown")
		}
	}()
	for {
		select {
		case <-done:
			t.Fatal("tray stopped early")
		case <-ctx.Done():
			t.Fatal("tray startup timed out")
		case <-time.After(50 * time.Millisecond):
			hwnd := win.FindWindow(class, nil)
			if hwnd != 0 && probe() == nil {
				if win.IsWindowVisible(hwnd) {
					t.Fatal("tray startup displayed a window")
				}
				if _, err := os.Stat(filepath.Join(dir, "vault.key")); err != nil {
					t.Fatal(err)
				}
				client := http.Client{Timeout: 3 * time.Second}
				r, err := client.Get("http://" + localAddr + "/api/accounts")
				if err != nil {
					t.Fatal(err)
				}
				r.Body.Close()
				if r.StatusCode != 200 {
					t.Fatalf("dashboard API status %d", r.StatusCode)
				}
				select {
				case <-opened:
					t.Fatal("tray launched a browser during startup")
				default:
				}
				// Exercise the real window's notification callback without opening a browser.
				if win.PostMessage(hwnd, wmTray, 0, 1<<16|win.WM_LBUTTONUP) == 0 {
					t.Fatal("could not deliver tray notification")
				}
				select {
				case url := <-opened:
					if url != "http://"+localAddr+"/" {
						t.Fatalf("tray opened %q", url)
					}
				case <-ctx.Done():
					t.Fatal("tray did not respond to a click")
				}
				return
			}
		}
	}
}
