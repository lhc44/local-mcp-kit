"""Exercise the GUI-subsystem Windows binary through real Win32 messages."""

import ctypes
from ctypes import wintypes
import json
import os
from pathlib import Path
import struct
import subprocess
import sys
import tempfile
import time
import urllib.parse
import urllib.request


exe = Path(sys.argv[1]).resolve()
header = exe.read_bytes()
pe_offset = struct.unpack_from("<I", header, 0x3C)[0]
assert struct.unpack_from("<H", header, pe_offset + 24 + 68)[0] == 2, "Windows GUI subsystem"

user32 = ctypes.WinDLL("user32", use_last_error=True)
user32.FindWindowW.argtypes = (wintypes.LPCWSTR, wintypes.LPCWSTR)
user32.FindWindowW.restype = wintypes.HWND
user32.IsWindowVisible.argtypes = (wintypes.HWND,)
user32.IsWindowVisible.restype = wintypes.BOOL
user32.GetPropW.argtypes = (wintypes.HWND, wintypes.LPCWSTR)
user32.GetPropW.restype = wintypes.HANDLE
user32.GetShellWindow.restype = wintypes.HWND
user32.GetDlgItem.argtypes = (wintypes.HWND, ctypes.c_int)
user32.GetDlgItem.restype = wintypes.HWND
shell32 = ctypes.WinDLL("shell32", use_last_error=True)
shell32.ExtractIconExW.argtypes = (wintypes.LPCWSTR, ctypes.c_int, ctypes.c_void_p, ctypes.c_void_p, wintypes.UINT)
shell32.ExtractIconExW.restype = wintypes.UINT
assert shell32.ExtractIconExW(str(exe), -1, None, None, 0) >= 1, "EXE is missing an icon resource"
user32.PostMessageW.argtypes = (wintypes.HWND, wintypes.UINT, wintypes.WPARAM, wintypes.LPARAM)
user32.PostMessageW.restype = wintypes.BOOL


class MonitorInfo(ctypes.Structure):
    _fields_ = [("size", wintypes.DWORD), ("monitor", wintypes.RECT),
                ("work", wintypes.RECT), ("flags", wintypes.DWORD)]


user32.MonitorFromWindow.argtypes = (wintypes.HWND, wintypes.DWORD)
user32.MonitorFromWindow.restype = wintypes.HMONITOR
user32.GetMonitorInfoW.argtypes = (wintypes.HMONITOR, ctypes.POINTER(MonitorInfo))
user32.GetMonitorInfoW.restype = wintypes.BOOL
user32.GetWindowRect.argtypes = (wintypes.HWND, ctypes.POINTER(wintypes.RECT))
user32.GetWindowRect.restype = wintypes.BOOL


def assert_centered(window):
    info = MonitorInfo(size=ctypes.sizeof(MonitorInfo))
    bounds = wintypes.RECT()
    assert user32.GetWindowRect(window, ctypes.byref(bounds))
    assert user32.GetMonitorInfoW(user32.MonitorFromWindow(window, 2), ctypes.byref(info))
    work = info.work
    assert work.left < bounds.left < bounds.right < work.right
    assert work.top < bounds.top < bounds.bottom < work.bottom
    assert abs((bounds.left - work.left) - (work.right - bounds.right)) <= 3
    assert abs((bounds.top - work.top) - (work.bottom - bounds.bottom)) <= 3


def eventually(action, description, seconds=35):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        value = action()
        if value:
            return value
        time.sleep(0.15)
    raise AssertionError(description)


with tempfile.TemporaryDirectory(prefix="Local MCP desktop ") as temp:
    env = dict(os.environ, APPDATA=temp, LOCAL_MCP_KIT_CONFIG=str(Path(temp) / "catalog.json"))
    process = subprocess.Popen([str(exe)], stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env)
    try:
        def workbench():
            assert process.poll() is None, "desktop process exited during startup"
            return user32.FindWindowW("LocalMCPKit.Workbench", "Local MCP Kit")

        window = eventually(workbench, "native workbench window was not created")
        def painted():
            assert not user32.GetPropW(window, "LocalMCPKit.WebViewFailed"), "WebView2 entered browser fallback"
            return user32.GetPropW(window, "LocalMCPKit.WebViewReady")

        eventually(lambda: user32.GetPropW(window, "LocalMCPKit.IconLoaded"), "native window could not load the EXE icon", 5)
        eventually(painted, "WebView2 did not render the stylesheet and catalog", 55)
        assert not user32.IsWindowVisible(user32.GetDlgItem(window, 102)), "loading screen still visible"
        assert user32.IsWindowVisible(window), "native workbench is hidden"
        assert_centered(window)
        url, fragment = process.stdout.readline().decode().strip().split("#", 1)
        key = urllib.parse.parse_qs(fragment)["key"][0]
        with urllib.request.urlopen(url, timeout=5) as response:
            assert b"Local MCP Kit" in response.read()

        user32.ShowWindow.argtypes = (wintypes.HWND, ctypes.c_int)
        user32.ShowWindow(window, 0)  # SW_HIDE also works on runners without a tray.
        eventually(lambda: not user32.IsWindowVisible(window), "test window did not hide", 5)
        duplicate = subprocess.run([str(exe)], capture_output=True, env=env, timeout=12)
        assert duplicate.returncode == 0, duplicate.stderr.decode(errors="replace")
        assert not duplicate.stdout, "second launch booted another workbench"
        eventually(lambda: user32.IsWindowVisible(window), "second launch did not restore the first window", 5)
        assert workbench() == window

        if user32.GetPropW(window, "LocalMCPKit.TrayReady"):
            assert user32.PostMessageW(window, 0x0010, 0, 0)
            def close_prompt():
                return user32.FindWindowW("#32770", "Local MCP Kit")

            prompt = eventually(close_prompt, "first close did not display the native action dialog", 5)
            assert user32.PostMessageW(prompt, 0x0400 + 113, 1, 0)  # TDM_CLICK_VERIFICATION
            assert user32.PostMessageW(prompt, 0x0400 + 102, 201, 0)  # TDM_CLICK_BUTTON, minimize to tray
            eventually(lambda: not user32.IsWindowVisible(window), "close did not hide to tray", 5)
            request = urllib.request.Request(url + "api/settings", headers={"X-Local-MCP-Key": key})
            with urllib.request.urlopen(request, timeout=5) as response:
                assert json.load(response)["closeAction"] == "tray"

            assert process.poll() is None, "closing the window stopped the tray process"
            assert user32.PostMessageW(window, 0x8001, 1, 0x0202)
            eventually(lambda: user32.IsWindowVisible(window), "tray click did not restore the window", 5)
            assert user32.PostMessageW(window, 0x0010, 0, 0)
            eventually(lambda: not user32.IsWindowVisible(window), "remembered close action was not applied", 5)
            assert not close_prompt(), "remembered action still displayed a prompt"
        else:
            assert not user32.GetShellWindow(), "shell is available but tray registration failed"
            print("Windows shell is unavailable in this runner session. Native window and exit will be tested.")

        assert user32.PostMessageW(window, 0x0111, 101, 0)  # Tray menu's Exit command
        assert process.wait(timeout=10) == 0
        print("Windows icon, rendered WebView2 workbench and desktop exit passed.")
    finally:
        if process.poll() is None:
            process.kill()
        _, diagnostic = process.communicate(timeout=10)
        if diagnostic:
            print(diagnostic.decode(errors="replace"), file=sys.stderr)


    broken = Path(temp) / "invalid-catalog.json"
    broken.write_bytes(b"{invalid")
    env["LOCAL_MCP_KIT_CONFIG"] = str(broken)
    process = subprocess.Popen([str(exe)], stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env)
    try:
        window = eventually(workbench, "fallback window was not created")
        eventually(lambda: user32.GetPropW(window, "LocalMCPKit.WebViewFailed"),
                   "invalid catalog did not show the native fallback", 55)
        assert user32.IsWindowVisible(window)
        assert user32.IsWindowVisible(user32.GetDlgItem(window, 102)), "browser fallback button is hidden"
        assert not user32.GetPropW(window, "LocalMCPKit.WebViewReady")
        assert user32.PostMessageW(window, 0x0111, 101, 0)
        assert process.wait(timeout=10) == 0
        print("Native browser fallback stayed available when catalog data could not be loaded.")
    finally:
        if process.poll() is None:
            process.kill()
        _, diagnostic = process.communicate(timeout=10)
        if diagnostic:
            print(diagnostic.decode(errors="replace"), file=sys.stderr)
