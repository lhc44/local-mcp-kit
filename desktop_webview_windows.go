package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/combridge"
	"github.com/wailsapp/go-webview2/pkg/webview2"
	"github.com/wailsapp/go-webview2/webviewloader"
)

type controllerCompleted interface {
	controllerCompleted(uintptr, *webview2.ICoreWebView2Controller) uintptr
}

type webMessageReceived interface {
	webMessageReceived(*webview2.ICoreWebView2WebMessageReceivedEventArgs) uintptr
}

type webProcessFailed interface {
	webProcessFailed()
}

func init() {
	combridge.RegisterVTable[combridge.IUnknown, controllerCompleted]("{6c4819f3-c9b7-4260-8127-c9f5bde7f68c}",
		func(this, code uintptr, controller *webview2.ICoreWebView2Controller) uintptr {
			return combridge.Resolve[controllerCompleted](this).controllerCompleted(code, controller)
		})
	combridge.RegisterVTable[combridge.IUnknown, webMessageReceived]("{57213f19-00e6-49fa-8e07-898ea01ecbd2}",
		func(this uintptr, _ *webview2.ICoreWebView2, args *webview2.ICoreWebView2WebMessageReceivedEventArgs) uintptr {
			return combridge.Resolve[webMessageReceived](this).webMessageReceived(args)
		})
	combridge.RegisterVTable[combridge.IUnknown, webProcessFailed]("{79e0aea4-990b-42d9-aa1d-0fcc2e5bc7f1}",
		func(this uintptr, _ *webview2.ICoreWebView2, _ *webview2.ICoreWebView2ProcessFailedEventArgs) uintptr {
			combridge.Resolve[webProcessFailed](this).webProcessFailed()
			return 0
		})
}

func stringsBeforeFragment(url string) string {
	origin, _, _ := strings.Cut(url, "#")
	return origin
}

func (d *desktop) startWebView() error {
	data, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	setTimer.Call(d.window, startupTimer, 20000, 0)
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
	callback := combridge.New[controllerCompleted](d)
	defer callback.Close()
	coreEnv := (*webview2.ICoreWebView2Environment)(unsafe.Pointer(env))
	// The generated wrapper in go-webview2 v1.0.23 passes the HWND by address.
	// The COM ABI expects the HWND value.
	hr, _, _ := coreEnv.Vtbl.CreateCoreWebView2Controller.Call(uintptr(unsafe.Pointer(coreEnv)), d.host, callback.Ref())
	if int32(hr) < 0 {
		d.failStartup("无法创建内置工作台。请用浏览器打开。", syscall.Errno(hr))
	}
	return 0
}

func (d *desktop) controllerCompleted(code uintptr, controller *webview2.ICoreWebView2Controller) uintptr {
	if d.failed || d.window == 0 {
		if controller != nil {
			_ = controller.Close()
		}
		return 0
	}
	if int32(code) < 0 || controller == nil {
		d.failStartup("无法创建内置工作台。请用浏览器打开。", fmt.Errorf("create WebView2 controller: 0x%08x", uint32(code)))
		return 0
	}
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
	defer core.Vtbl.CallRelease(unsafe.Pointer(core))
	settings, err := core.GetSettings()
	if err != nil {
		return err
	}
	defer settings.Vtbl.CallRelease(unsafe.Pointer(settings))
	// Win32 BOOL values must be passed by value.
	for _, option := range []struct {
		set   webview2.ComProc
		value uintptr
	}{
		{settings.Vtbl.PutIsWebMessageEnabled, 1},
		{settings.Vtbl.PutIsStatusBarEnabled, 0},
		{settings.Vtbl.PutAreDevToolsEnabled, 0},
	} {
		if hr, _, _ := option.set.Call(uintptr(unsafe.Pointer(settings)), option.value); int32(hr) < 0 {
			return syscall.Errno(hr)
		}
	}
	received := combridge.New[webMessageReceived](d)
	defer received.Close()
	failed := combridge.New[webProcessFailed](d)
	defer failed.Close()
	var receiveToken, failToken webview2.EventRegistrationToken
	for _, event := range []struct {
		add   webview2.ComProc
		ref   uintptr
		token *webview2.EventRegistrationToken
	}{
		{core.Vtbl.AddWebMessageReceived, received.Ref(), &receiveToken},
		{core.Vtbl.AddProcessFailed, failed.Ref(), &failToken},
	} {
		if hr, _, _ := event.add.Call(uintptr(unsafe.Pointer(core)), event.ref, uintptr(unsafe.Pointer(event.token))); int32(hr) < 0 {
			return syscall.Errno(hr)
		}
	}
	d.resize()
	if d.failed {
		return errors.New("could not set WebView2 bounds")
	}
	hr, _, _ := d.controller.Vtbl.PutIsVisible.Call(uintptr(unsafe.Pointer(d.controller)), 1)
	if int32(hr) < 0 {
		return syscall.Errno(hr)
	}
	return core.Navigate(d.url)
}

func (d *desktop) webMessageReceived(args *webview2.ICoreWebView2WebMessageReceivedEventArgs) uintptr {
	source, err := args.GetSource()
	if d.failed || err != nil || stringsBeforeFragment(source) != d.origin {
		return 0
	}
	message, err := args.TryGetWebMessageAsString()
	if err != nil {
		return 0
	}
	switch message {
	case "workbench-ready":
		postMessage.Call(d.window, desktopMessageWebReady, 0, 0)
	case "workbench-painted":
		postMessage.Call(d.window, desktopMessageWebPainted, 0, 0)
	case "workbench-error":
		d.failStartup("无法读取工作台配置。请用浏览器查看错误详情。", nil)
	}
	return 0
}

func (d *desktop) webProcessFailed() {
	d.failStartup("内置工作台已停止。请用浏览器继续。", errors.New("WebView2 process failed"))
}

func (d *desktop) closeWebView() {
	if d.controller != nil {
		controller := d.controller
		d.controller = nil
		_ = controller.Close()
		controller.Vtbl.CallRelease(unsafe.Pointer(controller))
	}
}

func setWebViewBounds(controller *webview2.ICoreWebView2Controller, bounds webview2.RECT) error {
	// Windows x64 passes RECT by address. ARM64 passes its two register words.
	if runtime.GOARCH == "arm64" {
		words := (*[2]uintptr)(unsafe.Pointer(&bounds))
		hr, _, _ := controller.Vtbl.PutBounds.Call(uintptr(unsafe.Pointer(controller)), words[0], words[1])
		if int32(hr) < 0 {
			return syscall.Errno(hr)
		}
		return nil
	}
	return controller.PutBounds(bounds)
}
