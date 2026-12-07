//go:build windows

package main

import (
	_ "embed"
	"encoding/binary"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

//go:embed assets/outpost.ico
var outpostICO []byte

const (
	wmDestroy        = 0x0002
	wmSetIcon        = 0x0080
	wmCommand        = 0x0111
	wmLButtonUp      = 0x0202
	wmLButtonDblClk  = 0x0203
	wmRButtonUp      = 0x0205
	wmContextMenu    = 0x007B
	wmUser           = 0x0400
	wmTrayCallback   = wmUser + 42
	ninBalloonClick  = wmUser + 5
	nimAdd           = 0x00000000
	nimModify        = 0x00000001
	nimDelete        = 0x00000002
	nifMessage       = 0x00000001
	nifIcon          = 0x00000002
	nifTip           = 0x00000004
	nifInfo          = 0x00000010
	niifInfo         = 0x00000001
	niifWarning      = 0x00000002
	niifUser         = 0x00000004
	niifLargeIcon    = 0x00000020
	mfString         = 0x00000000
	mfSeparator      = 0x00000800
	tpmRightButton   = 0x0002
	tpmReturnCmd     = 0x0100
	tpmNonotify      = 0x0080
	flashwCaption    = 0x00000001
	flashwTray       = 0x00000002
	flashwAll        = flashwCaption | flashwTray
	flashwTimerNoFG  = 0x0000000C
	iconSmall        = 0
	iconBig          = 1
	cmdTrayOpen      = 1001
	cmdTrayOnline    = 1002
	cmdTrayAway      = 1003
	cmdTrayBusy      = 1004
	cmdTrayInvisible = 1005
	cmdTrayQuit      = 1099
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type winPoint struct {
	x int32
	y int32
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      winPoint
}

type notifyIconDataW struct {
	cbSize            uint32
	hWnd              uintptr
	uID               uint32
	uFlags            uint32
	uCallbackMessage  uint32
	hIcon             uintptr
	szTip             [128]uint16
	dwState           uint32
	dwStateMask       uint32
	szInfo            [256]uint16
	uTimeoutOrVersion uint32
	szInfoTitle       [64]uint16
	dwInfoFlags       uint32
	guidItem          [16]byte
	hBalloonIcon      uintptr
}

type flashWInfo struct {
	cbSize    uint32
	hwnd      uintptr
	dwFlags   uint32
	uCount    uint32
	dwTimeout uint32
}

var (
	modUser32                   = syscall.NewLazyDLL("user32.dll")
	modShell32                  = syscall.NewLazyDLL("shell32.dll")
	modKernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procRegisterClassExW        = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW         = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW          = modUser32.NewProc("DefWindowProcW")
	procDestroyWindow           = modUser32.NewProc("DestroyWindow")
	procGetMessageW             = modUser32.NewProc("GetMessageW")
	procTranslateMessage        = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW        = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage         = modUser32.NewProc("PostQuitMessage")
	procPostMessageW            = modUser32.NewProc("PostMessageW")
	procSendMessageW            = modUser32.NewProc("SendMessageW")
	procCreatePopupMenu         = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW             = modUser32.NewProc("AppendMenuW")
	procSetMenuDefaultItem      = modUser32.NewProc("SetMenuDefaultItem")
	procTrackPopupMenu          = modUser32.NewProc("TrackPopupMenu")
	procDestroyMenu             = modUser32.NewProc("DestroyMenu")
	procGetCursorPos            = modUser32.NewProc("GetCursorPos")
	procSetForegroundWindow     = modUser32.NewProc("SetForegroundWindow")
	procShowWindow              = modUser32.NewProc("ShowWindow")
	procIsIconic                = modUser32.NewProc("IsIconic")
	procFindWindowW             = modUser32.NewProc("FindWindowW")
	procFlashWindowEx           = modUser32.NewProc("FlashWindowEx")
	procCreateIconFromResEx     = modUser32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon             = modUser32.NewProc("DestroyIcon")
	procLoadIconW               = modUser32.NewProc("LoadIconW")
	procShellNotifyIconW        = modShell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW        = modKernel32.NewProc("GetModuleHandleW")
	procCreateMutexW            = modKernel32.NewProc("CreateMutexW")
	procCloseHandle             = modKernel32.NewProc("CloseHandle")
	globalTray                  *TrayManager
	singleInstanceHandle        uintptr
)

type TrayManager struct {
	mu       sync.Mutex
	hwnd     uintptr
	hIconBig uintptr
	hIconSm  uintptr
	onShow   func()
	onStatus func(string)
	onQuit   func()
	ready    chan struct{}
	closed   bool
}

func extractICOFrame(ico []byte, desiredSize int) []byte {
	if len(ico) < 6 {
		return nil
	}
	count := int(binary.LittleEndian.Uint16(ico[4:6]))
	var best []byte
	bestDiff := 1 << 30
	for i := 0; i < count; i++ {
		off := 6 + i*16
		if off+16 > len(ico) {
			break
		}
		w := int(ico[off])
		if w == 0 {
			w = 256
		}
		bytesInRes := int(binary.LittleEndian.Uint32(ico[off+8 : off+12]))
		imgOffset := int(binary.LittleEndian.Uint32(ico[off+12 : off+16]))
		if imgOffset < 0 || bytesInRes <= 0 || imgOffset+bytesInRes > len(ico) {
			continue
		}
		diff := w - desiredSize
		if diff < 0 {
			diff = -diff
		}
		if diff < bestDiff {
			bestDiff = diff
			best = ico[imgOffset : imgOffset+bytesInRes]
		}
	}
	return best
}

func createHIcon(desired int) uintptr {
	frame := extractICOFrame(outpostICO, desired)
	if len(frame) > 0 {
		h, _, _ := procCreateIconFromResEx.Call(
			uintptr(unsafe.Pointer(&frame[0])),
			uintptr(len(frame)),
			1,
			0x00030000,
			uintptr(desired),
			uintptr(desired),
			0,
		)
		if h != 0 {
			return h
		}
	}
	// Fallback to standard application icon
	h, _, _ := procLoadIconW.Call(0, 32512)
	return h
}

func copyUTF16(dst []uint16, s string) {
	u, err := syscall.UTF16FromString(s)
	if err != nil {
		return
	}
	n := len(u)
	if n > len(dst) {
		n = len(dst)
		u[n-1] = 0
	}
	copy(dst[:n], u[:n])
}

func StartTray(onShow func(), onStatus func(string), onQuit func()) *TrayManager {
	tm := &TrayManager{
		onShow:   onShow,
		onStatus: onStatus,
		onQuit:   onQuit,
		ready:    make(chan struct{}),
	}
	globalTray = tm
	go tm.runLoop()
	return tm
}

func (tm *TrayManager) runLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString("OutpostTrayHiddenWnd")
	wndTitle, _ := syscall.UTF16PtrFromString("Outpost Tray")

	tm.hIconBig = createHIcon(32)
	tm.hIconSm = createHIcon(16)

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(trayWndProc),
		hInstance:     hInst,
		lpszClassName: className,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(wndTitle)),
		0,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	tm.mu.Lock()
	tm.hwnd = hwnd
	tm.mu.Unlock()
	close(tm.ready)

	if hwnd != 0 {
		nid := notifyIconDataW{
			cbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
			hWnd:             hwnd,
			uID:              1,
			uFlags:           nifMessage | nifIcon | nifTip,
			uCallbackMessage: wmTrayCallback,
			hIcon:            tm.hIconSm,
		}
		copyUTF16(nid.szTip[:], "Outpost")
		procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	}

	var msg winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func trayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	tm := globalTray
	switch msg {
	case wmTrayCallback:
		ev := uint32(lParam & 0xFFFF)
		switch ev {
		case wmLButtonUp, wmLButtonDblClk, ninBalloonClick:
			if tm != nil && tm.onShow != nil {
				go tm.onShow()
			}
		case wmRButtonUp, wmContextMenu:
			if tm != nil {
				tm.showContextMenu(hwnd)
			}
		}
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func (tm *TrayManager) showContextMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	addItem := func(id uintptr, label string) {
		p, _ := syscall.UTF16PtrFromString(label)
		procAppendMenuW.Call(menu, mfString, id, uintptr(unsafe.Pointer(p)))
	}
	addSep := func() {
		procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	}

	addItem(cmdTrayOpen, "Open Outpost")
	procSetMenuDefaultItem.Call(menu, cmdTrayOpen, 0)
	addSep()
	addItem(cmdTrayOnline, "Status: Online")
	addItem(cmdTrayAway, "Status: Away")
	addItem(cmdTrayBusy, "Status: Busy")
	addItem(cmdTrayInvisible, "Status: Invisible")
	addSep()
	addItem(cmdTrayQuit, "Quit Outpost")

	var pt winPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(
		menu,
		tpmRightButton|tpmReturnCmd|tpmNonotify,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		hwnd,
		0,
	)
	switch cmd {
	case cmdTrayOpen:
		if tm.onShow != nil {
			go tm.onShow()
		}
	case cmdTrayOnline:
		if tm.onStatus != nil {
			go tm.onStatus("Online")
		}
	case cmdTrayAway:
		if tm.onStatus != nil {
			go tm.onStatus("Away")
		}
	case cmdTrayBusy:
		if tm.onStatus != nil {
			go tm.onStatus("Busy")
		}
	case cmdTrayInvisible:
		if tm.onStatus != nil {
			go tm.onStatus("Invisible")
		}
	case cmdTrayQuit:
		if tm.onQuit != nil {
			go tm.onQuit()
		}
	}
}

func (tm *TrayManager) Notify(title, body string, urgent bool) {
	if tm == nil {
		return
	}
	<-tm.ready
	tm.mu.Lock()
	hwnd := tm.hwnd
	hIcon := tm.hIconBig
	closed := tm.closed
	tm.mu.Unlock()
	if closed || hwnd == 0 {
		return
	}

	flags := uint32(niifUser | niifLargeIcon)
	if urgent {
		flags = niifWarning | niifLargeIcon
	}
	nid := notifyIconDataW{
		cbSize:       uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:         hwnd,
		uID:          1,
		uFlags:       nifInfo,
		dwInfoFlags:  flags,
		hBalloonIcon: hIcon,
	}
	copyUTF16(nid.szInfoTitle[:], title)
	copyUTF16(nid.szInfo[:], body)
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (tm *TrayManager) SetTooltip(tip string) {
	if tm == nil {
		return
	}
	<-tm.ready
	tm.mu.Lock()
	hwnd := tm.hwnd
	closed := tm.closed
	tm.mu.Unlock()
	if closed || hwnd == 0 {
		return
	}
	nid := notifyIconDataW{
		cbSize: uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:   hwnd,
		uID:    1,
		uFlags: nifTip,
	}
	copyUTF16(nid.szTip[:], tip)
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (tm *TrayManager) Close() {
	if tm == nil {
		return
	}
	tm.mu.Lock()
	if tm.closed {
		tm.mu.Unlock()
		return
	}
	tm.closed = true
	hwnd := tm.hwnd
	hBig := tm.hIconBig
	hSm := tm.hIconSm
	tm.mu.Unlock()

	if hwnd != 0 {
		nid := notifyIconDataW{
			cbSize: uint32(unsafe.Sizeof(notifyIconDataW{})),
			hWnd:   hwnd,
			uID:    1,
		}
		procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
		procPostMessageW.Call(hwnd, wmDestroy, 0, 0)
	}
	if hBig != 0 {
		procDestroyIcon.Call(hBig)
	}
	if hSm != 0 {
		procDestroyIcon.Call(hSm)
	}
}

func ApplyAppWindowIcon(windowTitle string) {
	titlePtr, err := syscall.UTF16PtrFromString(windowTitle)
	if err != nil {
		return
	}
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(titlePtr)))
	if hwnd == 0 {
		return
	}
	if hBig := createHIcon(32); hBig != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconBig, hBig)
	}
	if hSm := createHIcon(16); hSm != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, hSm)
	}
}

func FlashAppWindow(windowTitle string, urgent bool) {
	titlePtr, err := syscall.UTF16PtrFromString(windowTitle)
	if err != nil {
		return
	}
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(titlePtr)))
	if hwnd == 0 {
		return
	}
	count := uint32(3)
	if urgent {
		count = 8
	}
	fwi := flashWInfo{
		cbSize:    uint32(unsafe.Sizeof(flashWInfo{})),
		hwnd:      hwnd,
		dwFlags:   flashwAll | flashwTimerNoFG,
		uCount:    count,
		dwTimeout: 0,
	}
	procFlashWindowEx.Call(uintptr(unsafe.Pointer(&fwi)))
}

func BringAppWindowToFront(windowTitle string) {
	titlePtr, err := syscall.UTF16PtrFromString(windowTitle)
	if err != nil {
		return
	}
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(titlePtr)))
	if hwnd == 0 {
		return
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		procShowWindow.Call(hwnd, 9) // SW_RESTORE only when minimized
	} else {
		procShowWindow.Call(hwnd, 5) // SW_SHOW preserves maximized state
	}
	procSetForegroundWindow.Call(hwnd)
}

func AcquireSingleInstance(windowTitle string, waitForUpdate bool) bool {
	namePtr, err := syscall.UTF16PtrFromString("Local\\OutpostSingleInstanceMutex")
	if err != nil {
		return true
	}
	attempts := 1
	if waitForUpdate {
		attempts = 20 // wait up to 4s for previous version to exit during self-update
	}
	for i := 0; i < attempts; i++ {
		h, _, lastErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(namePtr)))
		if h != 0 {
			if lastErr == syscall.Errno(183) { // ERROR_ALREADY_EXISTS
				procCloseHandle.Call(h)
				if waitForUpdate && i+1 < attempts {
					time.Sleep(200 * time.Millisecond)
					continue
				}
				BringAppWindowToFront(windowTitle)
				return false
			}
			singleInstanceHandle = h
			return true
		}
		break
	}
	return true
}

func ReleaseSingleInstance() {
	if singleInstanceHandle != 0 {
		procCloseHandle.Call(singleInstanceHandle)
		singleInstanceHandle = 0
	}
}
