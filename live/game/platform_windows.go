//go:build windows

package game

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// No cgo: user32, gdi32 and kernel32 are called through lazy procs. Nothing is
// injected into the game and no game memory is read: only documented window,
// input and screen APIs are used.
var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")

	procGetClassName      = user32.NewProc("GetClassNameW")
	procGetWindowText     = user32.NewProc("GetWindowTextW")
	procIsWindowVisible   = user32.NewProc("IsWindowVisible")
	procIsProcessInJob    = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")
	procIsHungAppWindow   = user32.NewProc("IsHungAppWindow")
	procIsIconic          = user32.NewProc("IsIconic")
	procShowWindow        = user32.NewProc("ShowWindow")
	procBringWindowToTop  = user32.NewProc("BringWindowToTop")
	procSetForeground     = user32.NewProc("SetForegroundWindow")
	procAttachThreadInput = user32.NewProc("AttachThreadInput")
	procGetClientRect     = user32.NewProc("GetClientRect")
	procClientToScreen    = user32.NewProc("ClientToScreen")
	procSetDPIAware       = user32.NewProc("SetProcessDPIAware")
)

const (
	swRestore                      = 9
	processQueryLimitedInformation = 0x1000
)

func newPlatform() platform {
	// Without this, Windows scales the coordinates of a high DPI screen.
	procSetDPIAware.Call()
	logs := ""
	if cache := os.Getenv("LOCALAPPDATA"); cache != "" {
		logs = filepath.Join(cache, "FiveM", "FiveM.app", "logs")
	}
	return platform{supported: true, sys: winSystem{}, in: winInput{}, grab: winGrab{}, keys: winHotkeys{}, logs: logs}
}

type winSystem struct{}

func (winSystem) Processes() ([]process, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	var list []process
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		list = append(list, process{entry.ProcessID, windows.UTF16ToString(entry.ExeFile[:])})
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return list, err
	}
	return list, nil
}

var (
	enumMu       sync.Mutex
	enumFound    []uintptr
	enumCallback = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(hwnd, _ uintptr) uintptr {
			enumFound = append(enumFound, hwnd)
			return 1
		})
	})
)

func (s winSystem) Windows() ([]window, error) {
	procs, err := s.Processes()
	if err != nil {
		return nil, err
	}
	names := make(map[uint32]string, len(procs))
	for _, p := range procs {
		names[p.PID] = p.Name
	}
	enumMu.Lock()
	enumFound = nil
	err = windows.EnumWindows(enumCallback(), nil)
	handles := enumFound
	enumMu.Unlock()
	if err != nil {
		return nil, err
	}
	var list []window
	for _, h := range handles {
		if visible, _, _ := procIsWindowVisible.Call(h); visible == 0 {
			continue
		}
		w := describe(h)
		w.Exe = names[w.PID]
		hung, _, _ := procIsHungAppWindow.Call(h)
		w.Hung = hung != 0
		w.Title = text(procGetWindowText, h)
		list = append(list, w)
	}
	return list, nil
}

func text(proc *windows.LazyProc, h uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := proc.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func describe(h uintptr) window {
	w := window{Handle: h, Class: text(procGetClassName, h)}
	windows.GetWindowThreadProcessId(windows.HWND(h), &w.PID)
	return w
}

func (winSystem) Foreground() (window, error) {
	h := uintptr(windows.GetForegroundWindow())
	if h == 0 {
		return window{}, nil
	}
	w := describe(h)
	process, err := windows.OpenProcess(processQueryLimitedInformation, false, w.PID)
	if err != nil {
		return w, nil
	}
	defer windows.CloseHandle(process)
	buf := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(process, 0, &buf[0], &size) == nil {
		w.Exe = filepath.Base(windows.UTF16ToString(buf[:size]))
	}
	return w, nil
}

// Focus uses the documented way around the foreground lock: attach to the input
// queue of the current foreground window for the duration of the call.
func (winSystem) Focus(h uintptr) error {
	if minimized, _, _ := procIsIconic.Call(h); minimized != 0 {
		procShowWindow.Call(h, swRestore)
	}
	if fg := windows.GetForegroundWindow(); fg != 0 && uintptr(fg) != h {
		current := windows.GetCurrentThreadId()
		other, _ := windows.GetWindowThreadProcessId(fg, nil)
		if other != current {
			procAttachThreadInput.Call(uintptr(current), uintptr(other), 1)
			defer procAttachThreadInput.Call(uintptr(current), uintptr(other), 0)
		}
	}
	procBringWindowToTop.Call(h)
	procSetForeground.Call(h)
	return nil
}

type winRect struct{ Left, Top, Right, Bottom int32 }

func (winSystem) Client(h uintptr) (rect, error) {
	var client winRect
	if r, _, err := procGetClientRect.Call(h, uintptr(unsafe.Pointer(&client))); r == 0 {
		return rect{}, err
	}
	origin := struct{ X, Y int32 }{}
	if r, _, err := procClientToScreen.Call(h, uintptr(unsafe.Pointer(&origin))); r == 0 {
		return rect{}, err
	}
	return rect{int(origin.X), int(origin.Y), int(client.Right - client.Left), int(client.Bottom - client.Top)}, nil
}

func (winSystem) Terminate(pid uint32) error {
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	if err := windows.TerminateProcess(handle, 1); err != nil {
		return err
	}
	windows.WaitForSingleObject(handle, 3000)
	return nil
}

func (winSystem) Open(target, args string) error {
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	var params *uint16
	if args != "" {
		if params, err = windows.UTF16PtrFromString(args); err != nil {
			return err
		}
	}
	if inJob() {
		return openFromShell(target, args)
	}
	verb, _ := windows.UTF16PtrFromString("open")
	if err := windows.ShellExecute(0, verb, file, params, nil, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("shell: %w", err)
	}
	return nil
}

// inJob tells whether Lugo runs inside a job object, as it does when an agent
// host groups its child processes. FiveM started from there inherits the job,
// and refuses to run: "This application should be launched directly from the
// shell or a web browser."
func inJob() bool {
	var in int32
	ok, _, _ := procIsProcessInJob.Call(uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&in)))
	return ok != 0 && in != 0
}

// openFromShell hands target to the running desktop shell, the documented
// behavior of explorer.exe given a path or a URL: the new explorer instance
// passes it to the existing one and exits, so the program starts as a child of
// the shell, outside Lugo's job. explorer.exe takes no arguments for target, so
// a game path given with a fivem:// link opens the link, which FiveM handles.
func openFromShell(target, args string) error {
	if strings.HasPrefix(strings.ToLower(args), "fivem://") {
		target = args
	} else if args != "" {
		return fmt.Errorf("shell: cannot pass arguments to %s from inside a job object", filepath.Base(target))
	}
	explorer := filepath.Join(os.Getenv("SystemRoot"), "explorer.exe")
	cmd := exec.Command(explorer, target)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("shell: %w", err)
	}
	// explorer.exe exits once the shell has the request, with status 1.
	go cmd.Wait()
	return nil
}
