//go:build windows

package game

import (
	"context"
	"errors"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procRegisterHotKey   = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey = user32.NewProc("UnregisterHotKey")
	procGetMessage       = user32.NewProc("GetMessageW")
	procPeekMessage      = user32.NewProc("PeekMessageW")
	procPostThreadMsg    = user32.NewProc("PostThreadMessageW")
)

const (
	modAlt      = 0x1
	modControl  = 0x2
	modNoRepeat = 0x4000
	vkF12       = 0x7B
	wmHotkey    = 0x0312
	wmQuit      = 0x0012
	hotkeyID    = 0x4C47 // "LG"
)

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	X, Y    int32
}

type winHotkeys struct{}

// Listen registers Ctrl+Alt+F12 and runs the message loop that receives it on a
// thread of its own: hotkey messages go to the thread that registered.
func (winHotkeys) Listen(ctx context.Context, press func()) error {
	registered := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		var msg winMsg
		procPeekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, wmQuit, wmQuit, 0) // creates the queue
		thread := windows.GetCurrentThreadId()
		// The previous configuration may still be releasing the hotkey.
		for attempt := 0; ; attempt++ {
			r, _, err := procRegisterHotKey.Call(0, hotkeyID, modControl|modAlt|modNoRepeat, vkF12)
			if r != 0 {
				break
			}
			if attempt == 5 {
				registered <- err
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		defer procUnregisterHotKey.Call(0, hotkeyID)
		registered <- nil
		stop := context.AfterFunc(ctx, func() { procPostThreadMsg.Call(uintptr(thread), wmQuit, 0, 0) })
		defer stop()
		for {
			if r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0); int32(r) <= 0 {
				return
			}
			if msg.Message == wmHotkey && msg.WParam == hotkeyID {
				press()
			}
		}
	}()
	select {
	case err := <-registered:
		return err
	case <-time.After(3 * time.Second):
		return errors.New("the hotkey registration did not answer")
	}
}
