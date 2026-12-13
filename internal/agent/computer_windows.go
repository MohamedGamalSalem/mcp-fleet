//go:build windows

package agent

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	winUser32 = syscall.NewLazyDLL("user32.dll")
	winGDI32  = syscall.NewLazyDLL("gdi32.dll")

	procSetProcessDpiAwarenessContext = winUser32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = winUser32.NewProc("SetProcessDPIAware")
	procGetSystemMetrics              = winUser32.NewProc("GetSystemMetrics")
	procEnumDisplayMonitors           = winUser32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW               = winUser32.NewProc("GetMonitorInfoW")
	procGetDC                         = winUser32.NewProc("GetDC")
	procReleaseDC                     = winUser32.NewProc("ReleaseDC")
	procSendInput                     = winUser32.NewProc("SendInput")
	procVkKeyScanW                    = winUser32.NewProc("VkKeyScanW")

	procCreateCompatibleDC     = winGDI32.NewProc("CreateCompatibleDC")
	procDeleteDC               = winGDI32.NewProc("DeleteDC")
	procCreateCompatibleBitmap = winGDI32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = winGDI32.NewProc("SelectObject")
	procBitBlt                 = winGDI32.NewProc("BitBlt")
	procGetDIBits              = winGDI32.NewProc("GetDIBits")
	procDeleteObject           = winGDI32.NewProc("DeleteObject")

	winDPIOnce sync.Once

	// Reuse a single callback across screenshots so we never exhaust Windows'
	// fixed syscall callback table.
	winMonitorMu   sync.Mutex
	winMonitorList []winMonitorEntry
	winMonitorCB   = syscall.NewCallback(winEnumMonitorProc)
)

const (
	smCXScreen        = 0
	smCYScreen        = 1
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79

	monitorInfoPrimary = 0x00000001

	srccopy      = 0x00CC0020
	captureblt   = 0x40000000
	biRGB        = 0
	dibRGBColors = 0

	inputMouse    = 0
	inputKeyboard = 1

	mouseEventMove        = 0x0001
	mouseEventLeftDown    = 0x0002
	mouseEventLeftUp      = 0x0004
	mouseEventRightDown   = 0x0008
	mouseEventRightUp     = 0x0010
	mouseEventWheel       = 0x0800
	mouseEventHWheel      = 0x1000
	mouseEventVirtualDesk = 0x4000
	mouseEventAbsolute    = 0x8000
	wheelDelta            = 120

	keyEventExtendedKey = 0x0001
	keyEventKeyUp       = 0x0002
	keyEventUnicode     = 0x0004

	vkBack    = 0x08
	vkTab     = 0x09
	vkReturn  = 0x0D
	vkShift   = 0x10
	vkControl = 0x11
	vkMenu    = 0x12
	vkEscape  = 0x1B
	vkSpace   = 0x20
	vkPrior   = 0x21
	vkNext    = 0x22
	vkEnd     = 0x23
	vkHome    = 0x24
	vkLeft    = 0x25
	vkUp      = 0x26
	vkRight   = 0x27
	vkDown    = 0x28
	vkDelete  = 0x2E
	vkLWin    = 0x5B
)

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type winMonitorInfo struct {
	CbSize  uint32
	Monitor winRect
	Work    winRect
	Flags   uint32
}

type winMonitorEntry struct {
	rect    winRect
	primary bool
}

type winBitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type winBitmapInfo struct {
	Header winBitmapInfoHeader
	Colors [1]uint32
}

// winMouseData matches Win32 MOUSEINPUT (32 bytes on 64-bit, 24 bytes on 32-bit).
type winMouseData struct {
	DX        int32
	DY        int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

// winKeybdData matches Win32 KEYBDINPUT padded to match sizeof(winMouseData).
type winKeybdData struct {
	Vk        uint16
	Scan      uint16
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
	_         [8]byte
}

// winInput matches Win32 INPUT (40 bytes on 64-bit, 28 bytes on 32-bit).
type winInput struct {
	Type uint32
	Data winMouseData
}

var (
	_ [unsafe.Sizeof(winMouseData{}) - unsafe.Sizeof(winKeybdData{})]byte
	_ [unsafe.Sizeof(winKeybdData{}) - unsafe.Sizeof(winMouseData{})]byte
)

func initWinDPI() {
	winDPIOnce.Do(func() {
		if err := procSetProcessDpiAwarenessContext.Find(); err == nil {
			// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 == (DPI_AWARENESS_CONTEXT)-4
			dpiPerMonitorV2 := ^uintptr(3)
			_, _, _ = procSetProcessDpiAwarenessContext.Call(dpiPerMonitorV2)
			return
		}
		if err := procSetProcessDPIAware.Find(); err == nil {
			_, _, _ = procSetProcessDPIAware.Call()
		}
	})
}

func winSystemMetric(index int) int {
	r, _, _ := procGetSystemMetrics.Call(uintptr(index))
	return int(int32(r))
}

func winEnumMonitorProc(hMon, hdc, lprc, lParam uintptr) uintptr {
	var mi winMonitorInfo
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
	if r != 0 {
		winMonitorList = append(winMonitorList, winMonitorEntry{
			rect:    mi.Monitor,
			primary: mi.Flags&monitorInfoPrimary != 0,
		})
	}
	return 1
}

func winEnumMonitors() []winRect {
	winMonitorMu.Lock()
	defer winMonitorMu.Unlock()

	winMonitorList = winMonitorList[:0]
	_, _, _ = procEnumDisplayMonitors.Call(0, 0, winMonitorCB, 0)

	var out []winRect
	for _, m := range winMonitorList {
		if m.primary {
			out = append([]winRect{m.rect}, out...)
		} else {
			out = append(out, m.rect)
		}
	}
	if len(out) == 0 {
		w := winSystemMetric(smCXScreen)
		h := winSystemMetric(smCYScreen)
		if w > 0 && h > 0 {
			out = append(out, winRect{Left: 0, Top: 0, Right: int32(w), Bottom: int32(h)})
		}
	}
	return out
}

func platformScreenshot(ctx context.Context, req ComputerScreenshotRequest) (screenCapture, error) {
	if err := ctx.Err(); err != nil {
		return screenCapture{}, err
	}
	initWinDPI()

	monitors := winEnumMonitors()
	if len(monitors) == 0 {
		return screenCapture{}, errors.New("no active Windows displays found")
	}
	if req.Display >= len(monitors) {
		return screenCapture{}, fmt.Errorf("display %d not found (%d active)", req.Display, len(monitors))
	}

	r := monitors[req.Display]
	w := int(r.Right - r.Left)
	h := int(r.Bottom - r.Top)
	if w <= 0 || h <= 0 {
		return screenCapture{}, fmt.Errorf("display %d has invalid dimensions %dx%d", req.Display, w, h)
	}

	hdcScreen, _, err := procGetDC.Call(0)
	if hdcScreen == 0 {
		return screenCapture{}, fmt.Errorf("GetDC failed: %w", err)
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, err := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return screenCapture{}, fmt.Errorf("CreateCompatibleDC failed: %w", err)
	}
	defer procDeleteDC.Call(hdcMem)

	hBitmap, _, err := procCreateCompatibleBitmap.Call(hdcScreen, uintptr(w), uintptr(h))
	if hBitmap == 0 {
		return screenCapture{}, fmt.Errorf("CreateCompatibleBitmap failed: %w", err)
	}
	defer procDeleteObject.Call(hBitmap)

	const hgdiError = ^uintptr(0)
	oldObj, _, err := procSelectObject.Call(hdcMem, hBitmap)
	if oldObj == 0 || oldObj == hgdiError {
		return screenCapture{}, fmt.Errorf("SelectObject failed: %w", err)
	}
	selected := true
	defer func() {
		if selected {
			_, _, _ = procSelectObject.Call(hdcMem, oldObj)
		}
	}()

	ok, _, err := procBitBlt.Call(
		hdcMem, 0, 0, uintptr(w), uintptr(h),
		hdcScreen, uintptr(r.Left), uintptr(r.Top),
		uintptr(srccopy|captureblt),
	)
	if ok == 0 {
		return screenCapture{}, fmt.Errorf("BitBlt failed (desktop may be locked or inaccessible): %w", err)
	}

	// GetDIBits requires hBitmap not to be selected into a DC.
	_, _, _ = procSelectObject.Call(hdcMem, oldObj)
	selected = false

	bi := winBitmapInfo{
		Header: winBitmapInfoHeader{
			Size:        uint32(unsafe.Sizeof(winBitmapInfoHeader{})),
			Width:       int32(w),
			Height:      -int32(h), // negative height requests a top-down DIB
			Planes:      1,
			BitCount:    32,
			Compression: biRGB,
		},
	}
	buf := make([]byte, w*h*4)
	lines, _, err := procGetDIBits.Call(
		hdcMem, hBitmap, 0, uintptr(h),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bi)),
		uintptr(dibRGBColors),
	)
	if lines == 0 {
		return screenCapture{}, fmt.Errorf("GetDIBits failed: %w", err)
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(buf); i += 4 {
		img.Pix[i+0] = buf[i+2] // R
		img.Pix[i+1] = buf[i+1] // G
		img.Pix[i+2] = buf[i+0] // B
		img.Pix[i+3] = 0xff     // A
	}

	data, mime, outW, outH, err := encodeScreenImage(img, req.MaxWidth)
	if err != nil {
		return screenCapture{}, err
	}

	return screenCapture{
		Data:          data,
		MIME:          mime,
		Width:         outW,
		Height:        outH,
		LogicalWidth:  w,
		LogicalHeight: h,
		OriginX:       int(r.Left),
		OriginY:       int(r.Top),
		Display:       req.Display,
	}, nil
}

func makeMouseInput(dx, dy int32, mouseData, flags uint32) winInput {
	return winInput{
		Type: inputMouse,
		Data: winMouseData{
			DX:        dx,
			DY:        dy,
			MouseData: mouseData,
			Flags:     flags,
		},
	}
}

func makeKeyInput(vk, scan uint16, flags uint32) winInput {
	in := winInput{Type: inputKeyboard}
	kd := winKeybdData{
		Vk:    vk,
		Scan:  scan,
		Flags: flags,
	}
	*(*winKeybdData)(unsafe.Pointer(&in.Data)) = kd
	return in
}

func winNormalizeMouse(x, y int) (int32, int32) {
	vx := winSystemMetric(smXVirtualScreen)
	vy := winSystemMetric(smYVirtualScreen)
	vw := winSystemMetric(smCXVirtualScreen)
	vh := winSystemMetric(smCYVirtualScreen)
	if vw <= 1 || vh <= 1 {
		vx, vy = 0, 0
		vw = winSystemMetric(smCXScreen)
		vh = winSystemMetric(smCYScreen)
	}
	if vw <= 1 {
		vw = 2
	}
	if vh <= 1 {
		vh = 2
	}
	nx := (int64(x-vx)*65535 + int64(vw-1)/2) / int64(vw-1)
	ny := (int64(y-vy)*65535 + int64(vh-1)/2) / int64(vh-1)
	if nx < 0 {
		nx = 0
	} else if nx > 65535 {
		nx = 65535
	}
	if ny < 0 {
		ny = 0
	} else if ny > 65535 {
		ny = 65535
	}
	return int32(nx), int32(ny)
}

func winSendInputs(inputs []winInput) error {
	if len(inputs) == 0 {
		return nil
	}
	r, _, err := procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(winInput{}),
	)
	if int(r) != len(inputs) {
		if r == 0 {
			return fmt.Errorf("SendInput blocked or failed (check Windows UIPI / elevated window or desktop input access): %w", err)
		}
		return fmt.Errorf("SendInput sent %d of %d events (check Windows UIPI / elevated window or desktop input access): %w", r, len(inputs), err)
	}
	return nil
}

func winModVK(mod string) (uint16, bool) {
	switch mod {
	case "shift":
		return vkShift, true
	case "ctrl":
		return vkControl, true
	case "alt":
		return vkMenu, true
	case "cmd":
		return vkLWin, true
	default:
		return 0, false
	}
}

func winAppendModDown(inputs []winInput, mods []string) []winInput {
	for _, m := range mods {
		if vk, ok := winModVK(m); ok {
			inputs = append(inputs, makeKeyInput(vk, 0, 0))
		}
	}
	return inputs
}

func winAppendModUp(inputs []winInput, mods []string) []winInput {
	for i := len(mods) - 1; i >= 0; i-- {
		if vk, ok := winModVK(mods[i]); ok {
			inputs = append(inputs, makeKeyInput(vk, 0, keyEventKeyUp))
		}
	}
	return inputs
}

func winSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func winLookupKey(key string) (vk uint16, extended bool, extraMods []string, err error) {
	lower := strings.ToLower(key)
	switch lower {
	case "return", "enter":
		return vkReturn, false, nil, nil
	case "tab":
		return vkTab, false, nil, nil
	case "escape", "esc":
		return vkEscape, false, nil, nil
	case "space":
		return vkSpace, false, nil, nil
	case "backspace":
		return vkBack, false, nil, nil
	case "delete":
		return vkDelete, true, nil, nil
	case "left":
		return vkLeft, true, nil, nil
	case "up":
		return vkUp, true, nil, nil
	case "right":
		return vkRight, true, nil, nil
	case "down":
		return vkDown, true, nil, nil
	case "home":
		return vkHome, true, nil, nil
	case "end":
		return vkEnd, true, nil, nil
	case "pageup":
		return vkPrior, true, nil, nil
	case "pagedown":
		return vkNext, true, nil, nil
	case "f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12":
		var n int
		if _, scanErr := fmt.Sscanf(lower, "f%d", &n); scanErr == nil && n >= 1 && n <= 12 {
			return uint16(0x70 + n - 1), false, nil, nil
		}
	}

	if len(key) == 1 {
		ch := key[0]
		if ch >= 'a' && ch <= 'z' {
			return uint16(0x41 + (ch - 'a')), false, nil, nil
		}
		if ch >= 'A' && ch <= 'Z' {
			return uint16(0x41 + (ch - 'A')), false, []string{"shift"}, nil
		}
		if ch >= '0' && ch <= '9' {
			return uint16(0x30 + (ch - '0')), false, nil, nil
		}
	}

	runes := []rune(key)
	if len(runes) == 1 && runes[0] <= 0xffff {
		r, _, _ := procVkKeyScanW.Call(uintptr(runes[0]))
		res := int16(r)
		if res != -1 {
			shiftState := byte(res >> 8)
			var mods []string
			if shiftState&1 != 0 {
				mods = append(mods, "shift")
			}
			if shiftState&2 != 0 {
				mods = append(mods, "ctrl")
			}
			if shiftState&4 != 0 {
				mods = append(mods, "alt")
			}
			return uint16(res & 0xff), false, mods, nil
		}
	}
	return 0, false, nil, fmt.Errorf("unsupported key %q", key)
}

func mergeWinMods(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	out := append([]string(nil), base...)
	for _, em := range extra {
		found := false
		for _, m := range out {
			if m == em {
				found = true
				break
			}
		}
		if !found {
			out = append(out, em)
		}
	}
	return out
}

func platformAction(ctx context.Context, req ComputerActionRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	initWinDPI()

	const absMove = mouseEventMove | mouseEventAbsolute | mouseEventVirtualDesk

	switch req.Action {
	case "click":
		nx, ny := winNormalizeMouse(req.X, req.Y)
		var ins []winInput
		ins = winAppendModDown(ins, req.Modifiers)
		ins = append(ins,
			makeMouseInput(nx, ny, 0, absMove),
			makeMouseInput(nx, ny, 0, absMove|mouseEventLeftDown),
			makeMouseInput(nx, ny, 0, absMove|mouseEventLeftUp),
		)
		ins = winAppendModUp(ins, req.Modifiers)
		return winSendInputs(ins)

	case "double_click":
		nx, ny := winNormalizeMouse(req.X, req.Y)
		var first []winInput
		first = winAppendModDown(first, req.Modifiers)
		first = append(first,
			makeMouseInput(nx, ny, 0, absMove),
			makeMouseInput(nx, ny, 0, absMove|mouseEventLeftDown),
			makeMouseInput(nx, ny, 0, absMove|mouseEventLeftUp),
		)
		if err := winSendInputs(first); err != nil {
			_ = winSendInputs(winAppendModUp(nil, req.Modifiers))
			return err
		}
		if err := winSleep(ctx, 20*time.Millisecond); err != nil {
			_ = winSendInputs(winAppendModUp(nil, req.Modifiers))
			return err
		}
		var second []winInput
		second = append(second,
			makeMouseInput(nx, ny, 0, absMove|mouseEventLeftDown),
			makeMouseInput(nx, ny, 0, absMove|mouseEventLeftUp),
		)
		second = winAppendModUp(second, req.Modifiers)
		return winSendInputs(second)

	case "right_click":
		nx, ny := winNormalizeMouse(req.X, req.Y)
		var ins []winInput
		ins = winAppendModDown(ins, req.Modifiers)
		ins = append(ins,
			makeMouseInput(nx, ny, 0, absMove),
			makeMouseInput(nx, ny, 0, absMove|mouseEventRightDown),
			makeMouseInput(nx, ny, 0, absMove|mouseEventRightUp),
		)
		ins = winAppendModUp(ins, req.Modifiers)
		return winSendInputs(ins)

	case "move":
		nx, ny := winNormalizeMouse(req.X, req.Y)
		return winSendInputs([]winInput{makeMouseInput(nx, ny, 0, absMove)})

	case "drag":
		sx, sy := winNormalizeMouse(req.X, req.Y)
		var start []winInput
		start = winAppendModDown(start, req.Modifiers)
		start = append(start,
			makeMouseInput(sx, sy, 0, absMove),
			makeMouseInput(sx, sy, 0, absMove|mouseEventLeftDown),
		)
		if err := winSendInputs(start); err != nil {
			cleanup := append([]winInput{makeMouseInput(sx, sy, 0, absMove|mouseEventLeftUp)}, winAppendModUp(nil, req.Modifiers)...)
			_ = winSendInputs(cleanup)
			return err
		}
		lastX, lastY := req.X, req.Y
		const steps = 5
		for i := 1; i <= steps; i++ {
			if err := winSleep(ctx, 15*time.Millisecond); err != nil {
				lx, ly := winNormalizeMouse(lastX, lastY)
				cleanup := append([]winInput{makeMouseInput(lx, ly, 0, absMove|mouseEventLeftUp)}, winAppendModUp(nil, req.Modifiers)...)
				_ = winSendInputs(cleanup)
				return err
			}
			ix := req.X + (req.ToX-req.X)*i/steps
			iy := req.Y + (req.ToY-req.Y)*i/steps
			nx, ny := winNormalizeMouse(ix, iy)
			if err := winSendInputs([]winInput{makeMouseInput(nx, ny, 0, absMove)}); err != nil {
				lx, ly := winNormalizeMouse(lastX, lastY)
				cleanup := append([]winInput{makeMouseInput(lx, ly, 0, absMove|mouseEventLeftUp)}, winAppendModUp(nil, req.Modifiers)...)
				_ = winSendInputs(cleanup)
				return err
			}
			lastX, lastY = ix, iy
		}
		ex, ey := winNormalizeMouse(req.ToX, req.ToY)
		end := []winInput{makeMouseInput(ex, ey, 0, absMove|mouseEventLeftUp)}
		end = winAppendModUp(end, req.Modifiers)
		return winSendInputs(end)

	case "scroll":
		var ins []winInput
		ins = winAppendModDown(ins, req.Modifiers)
		if req.X != 0 || req.Y != 0 {
			nx, ny := winNormalizeMouse(req.X, req.Y)
			ins = append(ins, makeMouseInput(nx, ny, 0, absMove))
		}
		if req.DY != 0 {
			ins = append(ins, makeMouseInput(0, 0, uint32(int32(req.DY*wheelDelta)), mouseEventWheel))
		}
		if req.DX != 0 {
			ins = append(ins, makeMouseInput(0, 0, uint32(int32(req.DX*wheelDelta)), mouseEventHWheel))
		}
		ins = winAppendModUp(ins, req.Modifiers)
		return winSendInputs(ins)

	case "type":
		units := utf16.Encode([]rune(req.Text))
		ins := make([]winInput, 0, len(units)*2+len(req.Modifiers)*2)
		ins = winAppendModDown(ins, req.Modifiers)
		for i := 0; i < len(units); i++ {
			u := units[i]
			if u == '\r' && i+1 < len(units) && units[i+1] == '\n' {
				continue
			}
			if u == '\n' || u == '\r' {
				ins = append(ins,
					makeKeyInput(vkReturn, 0, 0),
					makeKeyInput(vkReturn, 0, keyEventKeyUp),
				)
				continue
			}
			ins = append(ins,
				makeKeyInput(0, u, keyEventUnicode),
				makeKeyInput(0, u, keyEventUnicode|keyEventKeyUp),
			)
		}
		ins = winAppendModUp(ins, req.Modifiers)
		return winSendInputs(ins)

	case "key":
		vk, extended, extraMods, err := winLookupKey(req.Key)
		if err != nil {
			return err
		}
		mods := mergeWinMods(req.Modifiers, extraMods)
		var flags uint32
		if extended {
			flags = keyEventExtendedKey
		}
		var ins []winInput
		ins = winAppendModDown(ins, mods)
		ins = append(ins,
			makeKeyInput(vk, 0, flags),
			makeKeyInput(vk, 0, flags|keyEventKeyUp),
		)
		ins = winAppendModUp(ins, mods)
		return winSendInputs(ins)

	default:
		return fmt.Errorf("unsupported computer action %q", req.Action)
	}
}
