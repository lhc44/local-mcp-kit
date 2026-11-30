package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

const (
	desktopIconResource      = 1
	desktopClass             = "LocalMCPKit.Workbench"
	desktopTitle             = "Local MCP Kit"
	trayID                   = 1
	trayMessage              = 0x8001 // WM_APP + 1
	openCommand              = 100
	quitCommand              = 101
	browserCommand           = 102
	settingsCommand          = 103
	startupTimer             = 1
	desktopMessageWebReady   = 0x8002
	desktopMessageWebPainted = 0x8003
	desktopMessageWebFailed  = 0x8004
	desktopMessageActivate   = 0x8005
)

var (
	desktopUser32          = windows.NewLazySystemDLL("user32.dll")
	desktopShell           = windows.NewLazySystemDLL("shell32.dll")
	desktopGDI             = windows.NewLazySystemDLL("gdi32.dll")
	desktopScaling         = windows.NewLazySystemDLL("shcore.dll")
	findDesktopWindow      = desktopUser32.NewProc("FindWindowW")
	windowProcess          = desktopUser32.NewProc("GetWindowThreadProcessId")
	allowDesktopForeground = desktopUser32.NewProc("AllowSetForegroundWindow")
	allowDesktopMessage    = desktopUser32.NewProc("ChangeWindowMessageFilterEx")
	createDesktopMutex     = windows.NewLazySystemDLL("kernel32.dll").NewProc("CreateMutexExW")
	monitorFromPoint       = desktopUser32.NewProc("MonitorFromPoint")
	getMonitorInfo         = desktopUser32.NewProc("GetMonitorInfoW")
	getMonitorDPI          = desktopScaling.NewProc("GetDpiForMonitor")
	getStockObject         = desktopGDI.NewProc("GetStockObject")
	registerClass          = desktopUser32.NewProc("RegisterClassExW")
	createWindow           = desktopUser32.NewProc("CreateWindowExW")
	destroyWindow          = desktopUser32.NewProc("DestroyWindow")
	defaultWindow          = desktopUser32.NewProc("DefWindowProcW")
	getMessage             = desktopUser32.NewProc("GetMessageW")
	postMessage            = desktopUser32.NewProc("PostMessageW")
	translateMsg           = desktopUser32.NewProc("TranslateMessage")
	dispatchMsg            = desktopUser32.NewProc("DispatchMessageW")
	postQuit               = desktopUser32.NewProc("PostQuitMessage")
	showWindow             = desktopUser32.NewProc("ShowWindow")
	isIconic               = desktopUser32.NewProc("IsIconic")
	foreground             = desktopUser32.NewProc("SetForegroundWindow")
	messageBox             = desktopUser32.NewProc("MessageBoxW")
	loadIcon               = desktopUser32.NewProc("LoadIconW")
	loadImage              = desktopUser32.NewProc("LoadImageW")
	loadCursor             = desktopUser32.NewProc("LoadCursorW")
	registerMsg            = desktopUser32.NewProc("RegisterWindowMessageW")
	setProperty            = desktopUser32.NewProc("SetPropW")
	createMenu             = desktopUser32.NewProc("CreatePopupMenu")
	appendMenu             = desktopUser32.NewProc("AppendMenuW")
	destroyMenu            = desktopUser32.NewProc("DestroyMenu")
	cursorPos              = desktopUser32.NewProc("GetCursorPos")
	trackMenu              = desktopUser32.NewProc("TrackPopupMenu")
	notifyIcon             = desktopShell.NewProc("Shell_NotifyIconW")
	getClientRect          = desktopUser32.NewProc("GetClientRect")
	moveWindow             = desktopUser32.NewProc("MoveWindow")
	sendMessage            = desktopUser32.NewProc("SendMessageW")
	setWindowText          = desktopUser32.NewProc("SetWindowTextW")
	setTimer               = desktopUser32.NewProc("SetTimer")
	killTimer              = desktopUser32.NewProc("KillTimer")
	removeProperty         = desktopUser32.NewProc("RemovePropW")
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

type desktopRect struct{ Left, Top, Right, Bottom int32 }

type desktopMonitorInfo struct {
	size          uint32
	monitor, work desktopRect
	flags         uint32
}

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
	window, icon, smallIcon, taskbarCreated uintptr
	host, status, browserButton             uintptr
	inTray, ready, painted, failed, closing bool
	controller                              *edge.ICoreWebView2Controller
	url                                     string
	stderr                                  io.Writer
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

func claimDesktop(ctx context.Context) (func(), error) {
	const name = `Local\LocalMCPKit.Workbench`
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		handle, _, err := createDesktopMutex.Call(0, uintptr(unsafe.Pointer(desktopString(name))), 0, windows.SYNCHRONIZE)
		if handle == 0 {
			return nil, fmt.Errorf("create desktop instance mutex: %w", err)
		}
		if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return func() { _ = windows.CloseHandle(windows.Handle(handle)) }, nil
		}
		_ = windows.CloseHandle(windows.Handle(handle))
		window, _, _ := findDesktopWindow.Call(uintptr(unsafe.Pointer(desktopString(desktopClass))), 0)
		if window != 0 {
			// A process launched by the shell may have foreground permission.
			var pid uint32
			windowProcess.Call(window, uintptr(unsafe.Pointer(&pid)))
			if pid != 0 {
				allowDesktopForeground.Call(uintptr(pid))
			}
			posted, _, _ := postMessage.Call(window, desktopMessageActivate, 0, 0)
			if posted != 0 {
				return nil, nil
			}
		}
		select {
		case <-wait.Done():
			return nil, nil
		case <-ticker.C:
		}
	}
}

func openDesktop(ctx context.Context, url string, stderr io.Writer, boot <-chan string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d := desktop{url: url, stderr: stderr}
	if err := d.create(); err != nil {
		return err
	}
	defer func() {
		if d.window != 0 {
			destroyWindow.Call(d.window)
		}
	}()
	d.open()
	bootCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	window := d.window
	go forwardDesktopBoot(bootCtx, window, boot)
	if err := windows.CoInitializeEx(0, 2); err != nil && !errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		d.failStartup("内置工作台无法初始化。请用浏览器打开。", err)
		return d.run(ctx)
	}
	defer windows.CoUninitialize()
	defer d.closeWebView()
	if err := d.startWebView(); err != nil {
		d.failStartup("无法启动 WebView2。请用浏览器打开。", err)
	}
	return d.run(ctx)
}

func forwardDesktopBoot(ctx context.Context, window uintptr, boot <-chan string) {
	for {
		select {
		case <-ctx.Done():
			return
		case stage := <-boot:
			switch stage {
			case "ready":
				postMessage.Call(window, desktopMessageWebReady, 0, 0)
			case "painted":
				postMessage.Call(window, desktopMessageWebPainted, 0, 0)
			case "error":
				postMessage.Call(window, desktopMessageWebFailed, 0, 0)
			}
		}
	}
}

func desktopStartBounds() (x, y, width, height uintptr) {
	const defaultPosition = 0x80000000
	var point desktopPoint
	cursorPos.Call(uintptr(unsafe.Pointer(&point)))
	packed := uint64(uint32(point.x)) | uint64(uint32(point.y))<<32
	monitor, _, _ := monitorFromPoint.Call(uintptr(packed), 2) // MONITOR_DEFAULTTONEAREST
	info := desktopMonitorInfo{}
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, _ := getMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return defaultPosition, defaultPosition, 1200, 760
	}
	dpi := uint32(96)
	if getMonitorDPI.Find() == nil {
		var dx, dy uint32
		hr, _, _ := getMonitorDPI.Call(monitor, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy)))
		if hr == 0 && dx > 0 {
			dpi = dx
		}
	}
	work := info.work
	availableWidth, availableHeight := work.Right-work.Left, work.Bottom-work.Top
	w := min(int32(1320*dpi/96), availableWidth*86/100)
	h := min(int32(820*dpi/96), availableHeight*86/100)
	return uintptr(work.Left + (availableWidth-w)/2), uintptr(work.Top + (availableHeight-h)/2), uintptr(w), uintptr(h)
}

func (d *desktop) create() error {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	instance, _, callErr := kernel.NewProc("GetModuleHandleW").Call(0)
	if instance == 0 {
		return fmt.Errorf("load desktop process module: %w", callErr)
	}
	d.icon, _, _ = loadIcon.Call(instance, desktopIconResource)
	branded := d.icon != 0
	if !branded {
		d.icon, _, _ = loadIcon.Call(0, 32512) // IDI_APPLICATION
	}
	d.smallIcon, _, _ = loadImage.Call(instance, desktopIconResource, 1, 16, 16, 0x8000) // IMAGE_ICON | LR_SHARED
	if d.smallIcon == 0 {
		d.smallIcon = d.icon
	}
	cursor, _, _ := loadCursor.Call(0, 32512) // IDC_ARROW
	d.taskbarCreated, _, _ = registerMsg.Call(uintptr(unsafe.Pointer(desktopString("TaskbarCreated"))))
	class := desktopWindowClass{
		callback: syscall.NewCallback(d.handle), instance: instance, icon: d.icon,
		cursor: cursor, brush: 6, className: desktopString(desktopClass), smallIcon: d.smallIcon,
	}
	class.size = uint32(unsafe.Sizeof(class))
	atom, _, err := registerClass.Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		return fmt.Errorf("register desktop window: %w", err)
	}
	x, y, width, height := desktopStartBounds()
	window, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class.className)),
		uintptr(unsafe.Pointer(desktopString(desktopTitle))), 0x02cf0000, // WS_CLIPCHILDREN | WS_OVERLAPPEDWINDOW
		x, y, width, height, 0, 0, instance, 0)
	if window == 0 {
		return fmt.Errorf("create desktop window: %w", err)
	}
	d.window = window
	// A later launch may run at a different integrity level.
	allowDesktopMessage.Call(window, desktopMessageActivate, 1, 0) // MSGFLT_ALLOW
	if branded {
		setProperty.Call(window, uintptr(unsafe.Pointer(desktopString("LocalMCPKit.IconLoaded"))), 1)
	}
	d.host = d.control(instance, "STATIC", "", 0x42000000, 0) // WS_CHILD | WS_CLIPCHILDREN
	d.status = d.control(instance, "STATIC", "正在启动本地工作台…", 0x50000000, 0)
	d.browserButton = d.control(instance, "BUTTON", "用浏览器打开", 0x50010000, browserCommand)
	if d.host == 0 || d.status == 0 || d.browserButton == 0 {
		destroyWindow.Call(d.window)
		return errors.New("无法创建工作台窗口")
	}
	d.resize()
	d.addTray()
	return nil
}

func (d *desktop) control(instance uintptr, class, title string, style, id uintptr) uintptr {
	control, _, _ := createWindow.Call(0, uintptr(unsafe.Pointer(desktopString(class))),
		uintptr(unsafe.Pointer(desktopString(title))), style, 0, 0, 0, 0, d.window, id, instance, 0)
	font, _, _ := getStockObject.Call(17) // DEFAULT_GUI_FONT
	if control != 0 && font != 0 {
		sendMessage.Call(control, 0x0030, font, 1) // WM_SETFONT
	}
	return control
}

func (d *desktop) resize() {
	var bounds desktopRect
	if ok, _, _ := getClientRect.Call(d.window, uintptr(unsafe.Pointer(&bounds))); ok == 0 {
		return
	}
	var top int32
	if !d.ready {
		top = 152 // Leave room for the native startup controls while WebView2 loads.
	}
	bounds.Bottom = max(1, bounds.Bottom-top)
	moveWindow.Call(d.host, 0, uintptr(top), uintptr(bounds.Right), uintptr(bounds.Bottom), 1)
	moveWindow.Call(d.status, 32, 32, uintptr(max(0, bounds.Right-64)), 56, 1)
	moveWindow.Call(d.browserButton, 32, 100, 158, 36, 1)
	if d.controller != nil {
		if err := setWebViewBounds(d.controller, bounds); err != nil {
			d.failStartup("无法调整内置窗口。请用浏览器打开。", err)
		}
	}
}

func (d *desktop) failStartup(message string, err error) {
	if d.window == 0 {
		return
	}
	d.failed, d.ready, d.painted = true, false, false
	fmt.Fprintln(d.stderr, "Desktop:", message, err)
	killTimer.Call(d.window, startupTimer)
	removeProperty.Call(d.window, uintptr(unsafe.Pointer(desktopString("LocalMCPKit.WebViewReady"))))
	showWindow.Call(d.host, 0)
	setWindowText.Call(d.status, uintptr(unsafe.Pointer(desktopString(message))))
	showWindow.Call(d.status, 5)
	showWindow.Call(d.browserButton, 5)
	setProperty.Call(d.window, uintptr(unsafe.Pointer(desktopString("LocalMCPKit.WebViewFailed"))), 1)
}

func (d *desktop) openBrowser() {
	if err := openDashboardBrowser(d.url, d.stderr); err != nil {
		showDesktopError(err)
	}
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
	icon := desktopNotifyIcon{window: d.window, id: trayID, flags: 1 | 2 | 4, callback: trayMessage, icon: d.smallIcon}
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
		removeProperty.Call(d.window, uintptr(unsafe.Pointer(desktopString("LocalMCPKit.TrayReady"))))
		d.inTray = false
	}
}

func (d *desktop) open() {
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
	appendMenu.Call(menu, 0, settingsCommand, uintptr(unsafe.Pointer(desktopString("设置"))))
	appendMenu.Call(menu, 0, browserCommand, uintptr(unsafe.Pointer(desktopString("用浏览器打开"))))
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
		killTimer.Call(window, startupTimer)
		d.closeWebView()
		d.removeTray()
		d.window = 0
		postQuit.Call(0)
		return 0
	case 0x0003: // WM_MOVE
		if d.controller != nil {
			_ = d.controller.NotifyParentWindowPositionChanged()
		}
	case 0x0005: // WM_SIZE
		if d.host != 0 && wparam != 1 {
			d.resize()
		}
	case 0x0010: // WM_CLOSE
		d.closeRequested()
		return 0
	case 0x0111: // WM_COMMAND
		switch uint16(wparam) {
		case openCommand:
			d.open()
			return 0
		case quitCommand:
			destroyWindow.Call(window)
			return 0
		case settingsCommand:
			d.openSettings()
			return 0
		case browserCommand:
			d.openBrowser()
			return 0
		}
	case 0x0113: // WM_TIMER
		if wparam == startupTimer && !d.painted && !d.failed {
			d.failStartup("内置工作台加载超时。请用浏览器打开。", errors.New("WebView2 startup timed out"))
			return 0
		}
	case desktopMessageActivate:
		d.open()
		return 0
	case desktopMessageWebReady:
		if !d.failed && d.controller != nil {
			d.ready = true
			d.resize()
			if !d.failed {
				showWindow.Call(d.status, 0)
				showWindow.Call(d.browserButton, 0)
				showWindow.Call(d.host, 5)
				fmt.Fprintln(d.stderr, "Desktop: workbench loaded")
			}
		}
		return 0
	case desktopMessageWebPainted:
		if d.ready {
			d.painted = true
			killTimer.Call(d.window, startupTimer)
			setProperty.Call(d.window, uintptr(unsafe.Pointer(desktopString("LocalMCPKit.WebViewReady"))), 1)
		}
		return 0
	case desktopMessageWebFailed:
		d.failStartup("无法读取工作台配置。请用浏览器查看错误详情。", nil)
		return 0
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
		if !d.inTray {
			d.open()
		}
		return 0
	}
	result, _, _ := defaultWindow.Call(window, uintptr(message), wparam, lparam)
	return result
}
