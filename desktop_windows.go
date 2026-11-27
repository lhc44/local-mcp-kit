package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const (
	desktopClass = "LocalMCPKit.Workbench"
	desktopTitle = "Local MCP Kit"
	trayID       = 1
	trayMessage  = 0x8001 // WM_APP + 1
	openCommand  = 100
	quitCommand  = 101
)

var (
	desktopUser32 = windows.NewLazySystemDLL("user32.dll")
	desktopShell  = windows.NewLazySystemDLL("shell32.dll")
	registerClass = desktopUser32.NewProc("RegisterClassExW")
	createWindow  = desktopUser32.NewProc("CreateWindowExW")
	destroyWindow = desktopUser32.NewProc("DestroyWindow")
	defaultWindow = desktopUser32.NewProc("DefWindowProcW")
	getMessage    = desktopUser32.NewProc("GetMessageW")
	postMessage   = desktopUser32.NewProc("PostMessageW")
	translateMsg  = desktopUser32.NewProc("TranslateMessage")
	dispatchMsg   = desktopUser32.NewProc("DispatchMessageW")
	postQuit      = desktopUser32.NewProc("PostQuitMessage")
	showWindow    = desktopUser32.NewProc("ShowWindow")
	isIconic      = desktopUser32.NewProc("IsIconic")
	foreground    = desktopUser32.NewProc("SetForegroundWindow")
	messageBox    = desktopUser32.NewProc("MessageBoxW")
	loadIcon      = desktopUser32.NewProc("LoadIconW")
	loadCursor    = desktopUser32.NewProc("LoadCursorW")
	registerMsg   = desktopUser32.NewProc("RegisterWindowMessageW")
	setProperty   = desktopUser32.NewProc("SetPropW")
	createMenu    = desktopUser32.NewProc("CreatePopupMenu")
	appendMenu    = desktopUser32.NewProc("AppendMenuW")
	destroyMenu   = desktopUser32.NewProc("DestroyMenu")
	cursorPos     = desktopUser32.NewProc("GetCursorPos")
	trackMenu     = desktopUser32.NewProc("TrackPopupMenu")
	notifyIcon    = desktopShell.NewProc("Shell_NotifyIconW")
)

type desktopWindowClass struct {
	size, style                   uint32
	callback                      uintptr
	classExtra, windowExtra       int32
	instance, icon, cursor, brush uintptr
	menuName, className           *uint16
	smallIcon                     uintptr
}

type desktopPoint struct{ x, y int32 }

type desktopMessage struct {
	window  uintptr
	message uint32
	wparam  uintptr
	lparam  uintptr
	time    uint32
	point   desktopPoint
	private uint32
}

type desktopNotifyIcon struct {
	size                uint32
	window              uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, stateMask    uint32
	info                [256]uint16
	version             uint32
	infoTitle           [64]uint16
	infoFlags           uint32
	guid                windows.GUID
	balloonIcon         uintptr
}

type desktop struct {
	window, icon, taskbarCreated uintptr
	inTray                       bool
	webview                      *edge.Chromium
	url                          string
	stderr                       io.Writer
}

func desktopString(value string) *uint16 {
	return windows.StringToUTF16Ptr(value)
}

func showDesktopError(err error) {
	messageBox.Call(0, uintptr(unsafe.Pointer(desktopString(err.Error()))),
		uintptr(unsafe.Pointer(desktopString(desktopTitle))), 0x10)
}

func attachCLIConsole() {
	handles := []struct {
		id   uint32
		name string
		file **os.File
	}{
		{windows.STD_INPUT_HANDLE, "stdin", &os.Stdin},
		{windows.STD_OUTPUT_HANDLE, "stdout", &os.Stdout},
		{windows.STD_ERROR_HANDLE, "stderr", &os.Stderr},
	}
	missing := make([]bool, len(handles))
	needsConsole := false
	for i, item := range handles {
		handle, err := windows.GetStdHandle(item.id)
		missing[i] = err != nil || handle == 0 || handle == windows.InvalidHandle
		needsConsole = needsConsole || missing[i]
	}
	if !needsConsole {
		return
	}
	attach := windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")
	if ok, _, _ := attach.Call(0xffffffff); ok == 0 { // ATTACH_PARENT_PROCESS
		return
	}
	for i, item := range handles {
		if !missing[i] {
			continue
		}
		handle, err := windows.GetStdHandle(item.id)
		if err == nil && handle != 0 && handle != windows.InvalidHandle {
			*item.file = os.NewFile(uintptr(handle), item.name)
		}
	}
}

func openDesktop(ctx context.Context, url string, stderr io.Writer) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d := desktop{url: url, stderr: stderr}
	if err := d.create(); err != nil {
		return err
	}
	defer d.removeTray()
	defer func() {
		if d.window != 0 {
			destroyWindow.Call(d.window)
		}
	}()

	if version, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString(""); err != nil || version == "" {
		if !d.inTray {
			return errors.New("缺少 Microsoft Edge WebView2 Runtime。请安装运行时，或从终端用 ui --browser 打开。")
		}
		fmt.Fprintln(stderr, "WebView2 Runtime unavailable")
		d.open()
		return d.run(ctx)
	}
	if err := windows.CoInitializeEx(0, 2); err != nil && !errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		return fmt.Errorf("initialize desktop COM: %w", err)
	}
	defer windows.CoUninitialize()
	if err := d.embed(); err != nil {
		return err
	}
	defer d.webview.ShuttingDown()
	d.open()
	return d.run(ctx)
}

func (d *desktop) create() error {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	instance, _, callErr := kernel.NewProc("GetModuleHandleW").Call(0)
	if instance == 0 {
		return fmt.Errorf("load desktop process module: %w", callErr)
	}
	d.icon, _, _ = loadIcon.Call(0, 32512)    // IDI_APPLICATION
	cursor, _, _ := loadCursor.Call(0, 32512) // IDC_ARROW
	d.taskbarCreated, _, _ = registerMsg.Call(uintptr(unsafe.Pointer(desktopString("TaskbarCreated"))))
	class := desktopWindowClass{
		callback: syscall.NewCallback(d.handle), instance: instance, icon: d.icon,
		cursor: cursor, brush: 6, className: desktopString(desktopClass), smallIcon: d.icon,
	}
	class.size = uint32(unsafe.Sizeof(class))
	atom, _, err := registerClass.Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		return fmt.Errorf("register desktop window: %w", err)
	}
	const defaultPosition = 0x80000000
	window, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class.className)),
		uintptr(unsafe.Pointer(desktopString(desktopTitle))), 0x00cf0000, // WS_OVERLAPPEDWINDOW
		defaultPosition, defaultPosition, 1280, 850, 0, 0, instance, 0)
	if window == 0 {
		return fmt.Errorf("create desktop window: %w", err)
	}
	d.window = window
	d.addTray()
	return nil
}

func (d *desktop) embed() error {
	data, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	profile := filepath.Join(data, "local-mcp-kit", "WebView2")
	webview := edge.NewChromium()
	webview.DataPath = profile
	webview.SetGlobalPermission(edge.CoreWebView2PermissionStateDeny)
	webview.SetErrorCallback(func(err error) {
		fmt.Fprintln(d.stderr, err)
		showDesktopError(fmt.Errorf("打开工作台失败。可以使用 ui --browser 打开浏览器。\n\n%w", err))
		os.Exit(1) // Embed cannot recover from failed COM initialization.
	})
	webview.NavigationCompletedCallback = func(sender *edge.ICoreWebView2, _ *edge.ICoreWebView2NavigationCompletedEventArgs) {
		source, err := sender.GetSource()
		if err == nil && strings.HasPrefix(source, strings.SplitN(d.url, "#", 2)[0]) {
			setProperty.Call(d.window, uintptr(unsafe.Pointer(desktopString("LocalMCPKit.WebViewReady"))), 1)
		}
	}
	if !webview.Embed(d.window) {
		return errors.New("Windows 工作台无法初始化 WebView2")
	}
	d.webview = webview
	settings, err := webview.GetSettings()
	if err != nil {
		return err
	}
	err = errors.Join(settings.PutIsWebMessageEnabled(false), settings.PutAreDevToolsEnabled(false),
		settings.PutIsStatusBarEnabled(false))
	_ = settings.Release()
	if err != nil {
		return err
	}
	webview.Resize()
	core, err := webview.GetController().GetCoreWebView2()
	if err != nil {
		return err
	}
	defer core.Release()
	return core.Navigate(d.url)
}

func (d *desktop) run(ctx context.Context) error {
	window := d.window
	stop := context.AfterFunc(ctx, func() { postMessage.Call(window, 0x0111, quitCommand, 0) })
	defer stop()
	var message desktopMessage
	for {
		result, _, err := getMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		switch int32(result) {
		case 0:
			return nil
		case -1:
			return fmt.Errorf("read desktop window message: %w", err)
		}
		translateMsg.Call(uintptr(unsafe.Pointer(&message)))
		dispatchMsg.Call(uintptr(unsafe.Pointer(&message)))
	}
}

func (d *desktop) trayData() desktopNotifyIcon {
	icon := desktopNotifyIcon{window: d.window, id: trayID, flags: 1 | 2 | 4, callback: trayMessage, icon: d.icon}
	icon.size = uint32(unsafe.Sizeof(icon))
	copy(icon.tip[:], windows.StringToUTF16(desktopTitle))
	return icon
}

func (d *desktop) addTray() {
	icon := d.trayData()
	added, _, _ := notifyIcon.Call(0, uintptr(unsafe.Pointer(&icon))) // NIM_ADD
	d.inTray = added != 0
	if d.inTray {
		setProperty.Call(d.window, uintptr(unsafe.Pointer(desktopString("LocalMCPKit.TrayReady"))), 1)
	}
}

func (d *desktop) removeTray() {
	if d.inTray {
		icon := d.trayData()
		notifyIcon.Call(2, uintptr(unsafe.Pointer(&icon))) // NIM_DELETE
		d.inTray = false
	}
}

func (d *desktop) open() {
	if d.webview == nil {
		if err := openDashboardBrowser(d.url, d.stderr); err != nil {
			showDesktopError(err)
		}
		return
	}
	iconic, _, _ := isIconic.Call(d.window)
	mode := uintptr(5) // SW_SHOW
	if iconic != 0 {
		mode = 9 // SW_RESTORE
	}
	showWindow.Call(d.window, mode)
	foreground.Call(d.window)
}

func (d *desktop) showMenu() {
	menu, _, _ := createMenu.Call()
	if menu == 0 {
		return
	}
	defer destroyMenu.Call(menu)
	appendMenu.Call(menu, 0, openCommand, uintptr(unsafe.Pointer(desktopString("打开工作台"))))
	appendMenu.Call(menu, 0x800, 0, 0) // MF_SEPARATOR
	appendMenu.Call(menu, 0, quitCommand, uintptr(unsafe.Pointer(desktopString("退出"))))
	var point desktopPoint
	ok, _, _ := cursorPos.Call(uintptr(unsafe.Pointer(&point)))
	if ok == 0 {
		return
	}
	foreground.Call(d.window)
	command, _, _ := trackMenu.Call(menu, 0x102, uintptr(point.x), uintptr(point.y), 0, d.window, 0)
	postMessage.Call(d.window, 0, 0, 0)
	if command != 0 {
		postMessage.Call(d.window, 0x0111, command, 0)
	}
}

func (d *desktop) handle(window uintptr, message uint32, wparam, lparam uintptr) uintptr {
	switch message {
	case 0x0002: // WM_DESTROY
		d.removeTray()
		d.window = 0
		postQuit.Call(0)
		return 0
	case 0x0005: // WM_SIZE
		if d.webview != nil && wparam != 1 {
			d.webview.Resize()
		}
	case 0x0010: // WM_CLOSE
		if d.inTray && d.webview != nil {
			showWindow.Call(window, 0) // SW_HIDE
		} else {
			destroyWindow.Call(window)
		}
		return 0
	case 0x0111: // WM_COMMAND
		switch uint16(wparam) {
		case openCommand:
			d.open()
			return 0
		case quitCommand:
			destroyWindow.Call(window)
			return 0
		}
	case trayMessage:
		switch lparam {
		case 0x0202: // WM_LBUTTONUP
			d.open()
		case 0x0205: // WM_RBUTTONUP
			d.showMenu()
		}
		return 0
	}
	if d.taskbarCreated != 0 && uintptr(message) == d.taskbarCreated {
		d.addTray()
		if !d.inTray && d.webview != nil {
			d.open()
		}
		return 0
	}
	result, _, _ := defaultWindow.Call(window, uintptr(message), wparam, lparam)
	return result
}
