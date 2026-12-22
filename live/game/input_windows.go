//go:build windows

package game

import (
	"errors"
	"unsafe"
)

var (
	procSendInput        = user32.NewProc("SendInput")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
)

// INPUT as SendInput wants it. The union starts at the next pointer aligned
// offset (8 on 64 bit, 4 on 32 bit) and is as large as MOUSEINPUT. The
// keyboard and mouse variants are separate types with the same size.
type mouseInput struct {
	Type      uint32
	_         [unsafe.Sizeof(uintptr(0)) - 4]byte
	DX, DY    int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type keybdInput struct {
	Type      uint32
	_         [unsafe.Sizeof(uintptr(0)) - 4]byte
	Vk, Scan  uint16
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
	_         [8]byte
}

const (
	inputMouse    = 0
	inputKeyboard = 1

	keyExtended = 0x0001
	keyUp       = 0x0002
	keyUnicode  = 0x0004
	keyScanCode = 0x0008

	mouseMove       = 0x0001
	mouseLeftDown   = 0x0002
	mouseRightDown  = 0x0008
	mouseMiddleDown = 0x0020
	mouseXDown      = 0x0080
	mouseWheel      = 0x0800
	mouseVirtual    = 0x4000
	mouseAbsolute   = 0x8000
	wheelDelta      = 120

	smXVirtual  = 76
	smYVirtual  = 77
	smCXVirtual = 78
	smCYVirtual = 79
)

type winInput struct{}

func (winInput) Inject(ev inputEvent) error {
	switch ev.Kind {
	case evKey:
		flags := uint32(keyScanCode)
		if ev.Extended {
			flags |= keyExtended
		}
		if ev.Up {
			flags |= keyUp
		}
		return send(&keybdInput{Type: inputKeyboard, Scan: ev.Scan, Flags: flags}, unsafe.Sizeof(keybdInput{}))
	case evChar:
		flags := uint32(keyUnicode)
		if ev.Up {
			flags |= keyUp
		}
		return send(&keybdInput{Type: inputKeyboard, Scan: ev.Char, Flags: flags}, unsafe.Sizeof(keybdInput{}))
	}
	m := mouseInput{Type: inputMouse}
	switch ev.Kind {
	case evMouseMove:
		m.DX, m.DY, m.Flags = int32(ev.X), int32(ev.Y), mouseMove
	case evMouseTo:
		x0, y0, w, h := metric(smXVirtual), metric(smYVirtual), metric(smCXVirtual), metric(smCYVirtual)
		if w < 2 || h < 2 {
			return errors.New("the virtual screen size is unknown")
		}
		m.DX, m.DY = int32((ev.X-x0)*65535/(w-1)), int32((ev.Y-y0)*65535/(h-1))
		m.Flags = mouseMove | mouseAbsolute | mouseVirtual
	case evWheel:
		m.MouseData, m.Flags = uint32(int32(ev.Delta*wheelDelta)), mouseWheel
	case evButton:
		// Every up flag is its down flag shifted left once.
		m.Flags = map[int]uint32{1: mouseLeftDown, 2: mouseRightDown, 3: mouseMiddleDown, 4: mouseXDown, 5: mouseXDown}[ev.Button]
		if ev.Button >= 4 {
			m.MouseData = uint32(ev.Button - 3)
		}
		if ev.Up {
			m.Flags <<= 1
		}
	}
	return send(&m, unsafe.Sizeof(m))
}

func metric(index int) int {
	r, _, _ := procGetSystemMetrics.Call(uintptr(index))
	return int(int32(r))
}

func send[T any](in *T, size uintptr) error {
	n, _, err := procSendInput.Call(1, uintptr(unsafe.Pointer(in)), size)
	if n != 1 {
		return errors.New("SendInput was refused (is the game running as administrator?): " + err.Error())
	}
	return nil
}
