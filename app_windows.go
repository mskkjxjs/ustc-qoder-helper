package main

//go:generate go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

const (
	appTitle        = "USTC Qoder Helper"
	trayClass       = "USTCQoderHelper.Tray"
	wmTray          = win.WM_APP + 1
	wmOpen          = win.WM_APP + 2
	wmUpdate        = win.WM_APP + 3
	menuOpen        = 1
	menuQuit        = 2
	menuUpdate      = 3
	updateMenuLabel = "检查更新…"
)

func desktopDataDir() (string, error) {
	if dir := os.Getenv("DATA_DIR"); dir != "" {
		return dir, nil
	}
	// UserCacheDir resolves to %LOCALAPPDATA% on Windows.
	root, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "USTC-Qoder-Helper", "data"), nil
}

func desktopListener() (net.Listener, error) {
	l, err := net.Listen("tcp4", localAddr)
	if errors.Is(err, windows.WSAEADDRINUSE) || errors.Is(err, windows.WSAEACCES) {
		// Another application may already own the Docker default port.
		return net.Listen("tcp4", "127.0.0.1:0")
	}
	return l, err
}

func showDesktopError(message string) {
	win.MessageBox(0, windows.StringToUTF16Ptr(message), windows.StringToUTF16Ptr(appTitle), win.MB_OK|win.MB_ICONERROR)
}

func runApp(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := runDesktop(ctx, openBrowser)
	if err != nil {
		showDesktopError("无法运行 " + appTitle + "\n\n" + err.Error())
	}
	return err
}

func runDesktop(ctx context.Context, launch func(string) error) error {
	tray := &desktopTray{launch: launch}
	err := tray.run(ctx)
	if tray.update.staged.path == "" {
		return err
	}
	defer os.Remove(tray.update.staged.path)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return installUpdate(exe, tray.update.staged, launchUpdated)
}

func (tray *desktopTray) run(ctx context.Context) error {
	// A second launch asks the first instance to open its own dashboard.
	mutex, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(`Local\`+trayClass))
	if mutex != 0 {
		defer windows.CloseHandle(mutex)
	}
	class := windows.StringToUTF16Ptr(trayClass)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		for range 20 {
			if hwnd := win.FindWindow(class, nil); hwnd != 0 && win.PostMessage(hwnd, wmOpen, 0, 0) != 0 {
				return nil
			}
			time.Sleep(50 * time.Millisecond)
		}
		return errors.New("已有实例正在启动或退出，请稍后再试")
	}
	if err != nil {
		return err
	}
	dir, err := desktopDataDir()
	if err != nil {
		return err
	}
	listener, err := desktopListener()
	if err != nil {
		return fmt.Errorf("无法启动本机网页服务，%w", err)
	}
	defer listener.Close()

	if win.SUCCEEDED(win.CoInitializeEx(nil, win.COINIT_APARTMENTTHREADED)) {
		defer win.CoUninitialize()
	}
	tray.url = "http://" + listener.Addr().String() + "/"
	tray.taskbarCreated = win.RegisterWindowMessage(windows.StringToUTF16Ptr("TaskbarCreated"))
	instance := win.GetModuleHandle(nil)
	wc := win.WNDCLASSEX{
		CbSize:    uint32(unsafe.Sizeof(win.WNDCLASSEX{})),
		HInstance: instance, LpszClassName: class,
		LpfnWndProc: windows.NewCallback(tray.windowProc),
	}
	atom := win.RegisterClassEx(&wc)
	if atom == 0 {
		return errors.New("无法注册托盘窗口")
	}
	// win.UnregisterClass omits the instance handle required by UnregisterClassW.
	unregister := windows.NewLazySystemDLL("user32.dll").NewProc("UnregisterClassW")
	defer unregister.Call(uintptr(atom), uintptr(instance))
	// A hidden top-level window receives taskbar recreation broadcasts.
	hwnd := win.CreateWindowEx(win.WS_EX_TOOLWINDOW, class, windows.StringToUTF16Ptr(appTitle),
		win.WS_POPUP, 0, 0, 0, 0, 0, 0, instance, nil)
	if hwnd == 0 {
		return errors.New("无法创建托盘窗口")
	}
	defer win.DestroyWindow(hwnd)
	tray.menu = win.CreatePopupMenu()
	if tray.menu == 0 {
		return errors.New("无法创建托盘菜单")
	}
	defer win.DestroyMenu(tray.menu)
	if !tray.addItem(menuOpen, "打开任务看板") || !tray.addItem(menuUpdate, updateMenuLabel) || !tray.addItem(menuQuit, "退出") {
		return errors.New("无法添加托盘菜单项")
	}
	icon := win.HICON(win.LoadImage(instance, windows.StringToUTF16Ptr("APP"), win.IMAGE_ICON,
		win.GetSystemMetrics(win.SM_CXSMICON), win.GetSystemMetrics(win.SM_CYSMICON), win.LR_SHARED))
	if icon == 0 {
		// Allow go run without generated Windows resources.
		icon = win.LoadIcon(0, win.MAKEINTRESOURCE(win.IDI_APPLICATION))
	}
	tray.icon = win.NOTIFYICONDATA{
		CbSize: uint32(unsafe.Sizeof(win.NOTIFYICONDATA{})),
		HWnd:   hwnd, UID: 1, HIcon: icon, UCallbackMessage: wmTray,
		UFlags:   win.NIF_MESSAGE | win.NIF_ICON | win.NIF_TIP | win.NIF_SHOWTIP,
		UVersion: win.NOTIFYICON_VERSION_4,
	}
	copy(tray.icon.SzTip[:], windows.StringToUTF16(appTitle+" · 单击打开任务看板"))
	if !tray.addIcon() {
		return errors.New("无法添加托盘图标，请检查 Windows 资源管理器是否正在运行")
	}
	defer win.Shell_NotifyIcon(win.NIM_DELETE, &tray.icon)
	defer tray.update.stop()
	cleanupUpdate()

	ctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		err := serve(ctx, listener, dir)
		win.PostMessage(hwnd, win.WM_CLOSE, 0, 0)
		done <- err
	}()
	err = trayMessageLoop()
	cancel()
	return errors.Join(err, <-done)
}

type desktopTray struct {
	update         trayUpdate
	url            string
	launch         func(string) error
	taskbarCreated uint32
	icon           win.NOTIFYICONDATA
	menu           win.HMENU
	modern         bool
	lastOpen       time.Time
}

func (t *desktopTray) addIcon() bool {
	if !win.Shell_NotifyIcon(win.NIM_ADD, &t.icon) {
		return false
	}
	t.modern = win.Shell_NotifyIcon(win.NIM_SETVERSION, &t.icon)
	return true
}

func (t *desktopTray) addItem(id uint32, label string) bool {
	item := win.MENUITEMINFO{
		CbSize: uint32(unsafe.Sizeof(win.MENUITEMINFO{})),
		FMask:  win.MIIM_ID | win.MIIM_STRING, WID: id, DwTypeData: windows.StringToUTF16Ptr(label),
	}
	return win.InsertMenuItem(t.menu, ^uint32(0), true, &item)
}

func openBrowser(url string) error {
	return windows.ShellExecute(0, nil, windows.StringToUTF16Ptr(url), nil, nil, win.SW_SHOWNORMAL)
}

func (t *desktopTray) open() {
	// Windows can send both a mouse-up and a selection event for one click.
	if time.Since(t.lastOpen) < 500*time.Millisecond {
		return
	}
	t.lastOpen = time.Now()
	if err := t.launch(t.url); err != nil {
		showDesktopError("无法打开默认浏览器，请手动访问\n" + t.url)
	}
}

func (t *desktopTray) showMenu(hwnd win.HWND) {
	var pt win.POINT
	win.GetCursorPos(&pt)
	win.SetForegroundWindow(hwnd)
	id := win.TrackPopupMenu(t.menu, win.TPM_RETURNCMD|win.TPM_RIGHTBUTTON|win.TPM_BOTTOMALIGN, pt.X, pt.Y, 0, hwnd, nil)
	win.PostMessage(hwnd, win.WM_NULL, 0, 0)
	switch id {
	case menuOpen:
		t.open()
	case menuUpdate:
		t.beginUpdate(hwnd, updateInfo{})
	case menuQuit:
		win.PostQuitMessage(0)
	}
}

func (t *desktopTray) windowProc(hwnd win.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmTray:
		switch uint16(lParam) {
		case win.WM_LBUTTONUP, win.NIN_SELECT, win.NIN_KEYSELECT:
			t.open()
		case win.WM_CONTEXTMENU:
			t.showMenu(hwnd)
		case win.WM_RBUTTONUP:
			if !t.modern {
				t.showMenu(hwnd)
			}
		}
	case wmOpen:
		t.open()
	case wmUpdate:
		t.finishUpdate(hwnd)
	case win.WM_CLOSE:
		win.PostQuitMessage(0)
	case win.WM_ENDSESSION:
		if wParam != 0 {
			win.PostQuitMessage(0)
		}
	default:
		if msg != 0 && msg == t.taskbarCreated {
			t.addIcon()
		}
		return win.DefWindowProc(hwnd, msg, wParam, lParam)
	}
	return 0
}

func trayMessageLoop() error {
	var msg win.MSG
	for {
		switch win.GetMessage(&msg, 0, 0, 0) {
		case -1:
			return errors.New("无法接收托盘消息")
		case 0:
			return nil
		}
		win.TranslateMessage(&msg)
		win.DispatchMessage(&msg)
	}
}
