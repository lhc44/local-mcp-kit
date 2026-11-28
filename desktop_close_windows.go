package main

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	closeToTray = 201
	closeExit   = 202
)

var taskDialogIndirect = windows.NewLazySystemDLL("comctl32.dll").NewProc("TaskDialogIndirect")

type taskDialogPointer [unsafe.Sizeof(uintptr(0))]byte

func taskPointer(value uintptr) (packed taskDialogPointer) {
	for i := range packed {
		packed[i] = byte(value >> (8 * i))
	}
	return packed
}

// Windows headers pack TASKDIALOGCONFIG and TASKDIALOG_BUTTON at one-byte
// alignment, including their pointers on both 64-bit Windows architectures.
type taskDialogButton struct {
	ID    uint32
	Label taskDialogPointer
}

type taskDialogConfig struct {
	Size                                     uint32
	Parent, Instance                         taskDialogPointer
	Flags, CommonButtons                     uint32
	Title, Icon, Instruction, Content        taskDialogPointer
	ButtonCount                              uint32
	Buttons                                  taskDialogPointer
	DefaultButton, RadioCount                uint32
	Radios                                   taskDialogPointer
	DefaultRadio                             uint32
	Verification, Expanded, Expand, Collapse taskDialogPointer
	FooterIcon, Footer, Callback, Data       taskDialogPointer
	Width                                    uint32
}

func (d *desktop) chooseCloseAction() (uint32, bool) {
	title := desktopString(desktopTitle)
	instruction := desktopString("关闭工作台")
	content := desktopString("最小化后，后台工作台仍可用，可从系统托盘重新打开。")
	verify := desktopString("记住我的选择，下次不再询问")
	toTray := desktopString("最小化到托盘")
	exit := desktopString("直接退出")
	cancel := desktopString("取消")
	var pin runtime.Pinner
	defer pin.Unpin()
	for _, text := range []*uint16{title, instruction, content, verify, toTray, exit, cancel} {
		pin.Pin(text)
	}
	buttons := []taskDialogButton{
		{closeToTray, taskPointer(uintptr(unsafe.Pointer(toTray)))},
		{closeExit, taskPointer(uintptr(unsafe.Pointer(exit)))},
		{2, taskPointer(uintptr(unsafe.Pointer(cancel)))}, // IDCANCEL
	}
	pin.Pin(&buttons[0])
	config := taskDialogConfig{
		Parent: taskPointer(d.window), Flags: 0x0008 | 0x1000, // ALLOW_DIALOG_CANCELLATION | POSITION_RELATIVE_TO_WINDOW
		Title:        taskPointer(uintptr(unsafe.Pointer(title))),
		Instruction:  taskPointer(uintptr(unsafe.Pointer(instruction))),
		Content:      taskPointer(uintptr(unsafe.Pointer(content))),
		Verification: taskPointer(uintptr(unsafe.Pointer(verify))),
		ButtonCount:  uint32(len(buttons)), Buttons: taskPointer(uintptr(unsafe.Pointer(&buttons[0]))),
		DefaultButton: closeToTray,
	}
	config.Size = uint32(unsafe.Sizeof(config))
	var selection, remember uint32
	hr := uintptr(0x80004005) // E_FAIL
	if taskDialogIndirect.Find() == nil {
		hr, _, _ = taskDialogIndirect.Call(uintptr(unsafe.Pointer(&config)), uintptr(unsafe.Pointer(&selection)), 0, uintptr(unsafe.Pointer(&remember)))
	}
	if int32(hr) >= 0 {
		return selection, remember != 0
	}
	// Keep closing available if the system's native task dialog cannot load.
	text := desktopString("最小化到系统托盘？\n\n是：最小化　否：直接退出　取消：返回工作台")
	choice, _, _ := messageBox.Call(d.window, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 3|0x20)
	switch choice {
	case 6:
		return closeToTray, false
	case 7:
		return closeExit, false
	default:
		return 2, false
	}
}

func (d *desktop) closeRequested() {
	if d.closing {
		return
	}
	if !d.inTray {
		destroyWindow.Call(d.window)
		return
	}
	d.closing = true
	defer func() { d.closing = false }()
	p := defaultPreferences()
	path, err := preferencesPath()
	if err == nil {
		if saved, err := loadPreferences(path); err == nil {
			p = saved
		}
	}
	if p.CloseAction == "ask" {
		choice, remember := d.chooseCloseAction()
		if choice == closeToTray {
			p.CloseAction = "tray"
		} else if choice == closeExit {
			p.CloseAction = "exit"
		} else {
			return
		}
		if remember {
			if path == "" {
				showDesktopError(err)
			} else if err := updatePreferences(path, func(current *preferences) { current.CloseAction = p.CloseAction }); err != nil {
				showDesktopError(err)
			}
		}
	}
	if d.window == 0 {
		return
	}
	if p.CloseAction == "tray" && d.inTray {
		showWindow.Call(d.window, 0)
	} else {
		destroyWindow.Call(d.window)
	}
}
