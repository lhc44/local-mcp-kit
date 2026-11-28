package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/combridge"
	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
)

type controllerCompleted interface {
	controllerCompleted(uintptr, *edge.ICoreWebView2Controller) uintptr
}

type webProcessFailed interface {
	webProcessFailed(*edge.ICoreWebView2ProcessFailedEventArgs)
}

const (
	// Slots in the base WebView2 COM interfaces. The edge package keeps
	// these methods or their native handler parameter definitions private.
	environmentCreateController = 3
	controllerPutBounds         = 6
	controllerClose             = 24
	coreAddProcessFailed        = 25
)

func comSlot(object unsafe.Pointer, slot uintptr) edge.ComProc {
	table := *(*unsafe.Pointer)(object)
	return *(*edge.ComProc)(unsafe.Add(table, slot*unsafe.Sizeof(uintptr(0))))
}

func init() {
	combridge.RegisterVTable[combridge.IUnknown, controllerCompleted]("{6c4819f3-c9b7-4260-8127-c9f5bde7f68c}",
		func(this, code uintptr, controller *edge.ICoreWebView2Controller) uintptr {
			return combridge.Resolve[controllerCompleted](this).controllerCompleted(code, controller)
		})
	combridge.RegisterVTable[combridge.IUnknown, webProcessFailed]("{79e0aea4-990b-42d9-aa1d-0fcc2e5bc7f1}",
		func(this uintptr, _ *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) uintptr {
			combridge.Resolve[webProcessFailed](this).webProcessFailed(args)
			return 0
		})
}

func (d *desktop) startWebView() error {
	data, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	setTimer.Call(d.window, startupTimer, 45000, 0)
	// This view only serves the loopback workbench. Software rendering also
	// avoids a blank surface on machines with an incompatible GPU driver.
	return webviewloader.CreateCoreWebView2EnvironmentWithOptions(d,
		webviewloader.WithUserDataFolder(filepath.Join(data, "local-mcp-kit", "workbench-webview")),
		webviewloader.WithAdditionalBrowserArguments("--no-proxy-server --disable-gpu"),
	)
}

func (d *desktop) EnvironmentCompleted(code webviewloader.HRESULT, env *webviewloader.ICoreWebView2Environment) webviewloader.HRESULT {
	if d.failed || d.window == 0 {
		return 0
	}
	if code < 0 || env == nil {
		d.failStartup("无法启动 WebView2。请用浏览器打开。", fmt.Errorf("create WebView2 environment: 0x%08x", uint32(code)))
		return 0
	}
	fmt.Fprintln(d.stderr, "Desktop: WebView2 environment ready")
	callback := combridge.New[controllerCompleted](d)
	defer callback.Close()
	coreEnv := unsafe.Pointer(env)
	hr, _, _ := comSlot(coreEnv, environmentCreateController).Call(uintptr(coreEnv), d.host, callback.Ref())
	if int32(hr) < 0 {
		d.failStartup("无法创建内置工作台。请用浏览器打开。", syscall.Errno(hr))
	}
	return 0
}

func (d *desktop) controllerCompleted(code uintptr, controller *edge.ICoreWebView2Controller) uintptr {
	if d.failed || d.window == 0 {
		if controller != nil {
			closeController(controller)
		}
		return 0
	}
	if int32(code) < 0 || controller == nil {
		d.failStartup("无法创建内置工作台。请用浏览器打开。", fmt.Errorf("create WebView2 controller: 0x%08x", uint32(code)))
		return 0
	}
	fmt.Fprintln(d.stderr, "Desktop: WebView2 controller ready")
	controller.AddRef()
	d.controller = controller
	if err := d.configureWebView(); err != nil {
		d.failStartup("无法加载内置工作台。请用浏览器打开。", err)
	}
	return 0
}

func (d *desktop) configureWebView() error {
	core, err := d.controller.GetCoreWebView2()
	if err != nil {
		return err
	}
	defer core.Release()
	settings, err := core.GetSettings()
	if err != nil {
		return err
	}
	defer settings.Release()
	if err := errors.Join(settings.PutIsWebMessageEnabled(false), settings.PutIsStatusBarEnabled(false),
		settings.PutAreDevToolsEnabled(false), settings.PutAreDefaultScriptDialogsEnabled(false),
		settings.PutAreHostObjectsAllowed(false)); err != nil {
		return err
	}
	failed := combridge.New[webProcessFailed](d)
	defer failed.Close()
	var token int64
	obj := unsafe.Pointer(core)
	if hr, _, _ := comSlot(obj, coreAddProcessFailed).Call(uintptr(obj), failed.Ref(), uintptr(unsafe.Pointer(&token))); int32(hr) < 0 {
		return syscall.Errno(hr)
	}
	d.resize()
	if d.failed {
		return errors.New("could not set WebView2 bounds")
	}
	if err := d.controller.PutIsVisible(true); err != nil {
		return err
	}
	// Start with a visible WebView below the native startup panel. A hidden
	// host can suspend WebView2 painting on some Windows configurations.
	showWindow.Call(d.host, 5)
	fmt.Fprintln(d.stderr, "Desktop: navigating to workbench")
	return core.Navigate(d.url + "&desktop=1")
}

func (d *desktop) webProcessFailed(args *edge.ICoreWebView2ProcessFailedEventArgs) {
	if d.controller == nil {
		return
	}
	kind, err := args.GetProcessFailedKind()
	if err == nil && kind > edge.COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_UNRESPONSIVE {
		return
	}
	d.failStartup("内置工作台已停止。请用浏览器继续。", fmt.Errorf("WebView2 process failed: %d", kind))
}

func (d *desktop) closeWebView() {
	if d.controller != nil {
		controller := d.controller
		d.controller = nil
		closeController(controller)
		controller.Release()
	}
}

func closeController(controller *edge.ICoreWebView2Controller) {
	obj := unsafe.Pointer(controller)
	comSlot(obj, controllerClose).Call(uintptr(obj))
}

func setWebViewBounds(controller *edge.ICoreWebView2Controller, bounds desktopRect) error {
	obj := unsafe.Pointer(controller)
	setBounds := comSlot(obj, controllerPutBounds)
	// Windows x64 passes RECT by address. ARM64 passes its two register words.
	var hr uintptr
	if runtime.GOARCH == "arm64" {
		words := (*[2]uintptr)(unsafe.Pointer(&bounds))
		hr, _, _ = setBounds.Call(uintptr(obj), words[0], words[1])
	} else {
		hr, _, _ = setBounds.Call(uintptr(obj), uintptr(unsafe.Pointer(&bounds)))
	}
	if int32(hr) < 0 {
		return syscall.Errno(hr)
	}
	return nil
}

func (d *desktop) openSettings() {
	d.open()
	if d.ready && !d.failed && d.controller != nil {
		core, err := d.controller.GetCoreWebView2()
		if err == nil {
			defer core.Release()
			if core.ExecuteScript("window.openWorkbenchSettings()", nil) == nil {
				return
			}
		}
	}
	if err := openDashboardBrowser(d.url+"&settings=1", d.stderr); err != nil {
		showDesktopError(err)
	}
}
