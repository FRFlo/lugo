package game

import (
	"context"
	"image"
	"regexp"
	"strings"
)

// Everything that touches the operating system sits behind these small
// interfaces. platform_windows.go implements them with user32, gdi32 and
// kernel32 calls (no cgo); platform_other.go reports "unsupported". The logic
// of the package is tested on any system with fakes.

type process struct {
	PID  uint32
	Name string
}

type window struct {
	Handle uintptr
	PID    uint32
	Class  string
	Title  string
	// Exe is the base name of the owning process.
	Exe  string
	Hung bool
}

// rect is in screen pixels.
type rect struct{ X, Y, W, H int }

type system interface {
	Processes() ([]process, error)
	// Windows lists the visible top-level windows.
	Windows() ([]window, error)
	Foreground() (window, error)
	// Focus asks Windows to bring the window to the foreground. The caller
	// verifies the result: Windows may refuse.
	Focus(handle uintptr) error
	// Client returns the client area of a window in screen coordinates.
	Client(handle uintptr) (rect, error)
	Terminate(pid uint32) error
	// Open starts a program or a URL through the shell.
	Open(target, args string) error
}

type eventKind int

const (
	evKey       eventKind = iota // scan code
	evChar                       // one UTF-16 unit
	evMouseMove                  // relative, in pixels
	evMouseTo                    // absolute, in screen pixels
	evButton                     // Button 1 to 5
	evWheel                      // Delta in notches, positive scrolls up
)

type inputEvent struct {
	Kind     eventKind
	Scan     uint16
	Extended bool
	Char     uint16
	Button   int
	Up       bool
	X, Y     int
	Delta    int
}

type injector interface {
	Inject(inputEvent) error
}

// grabber copies a rectangle of the screen as it is composed on screen.
type grabber interface {
	Grab(rect) (*image.RGBA, error)
}

type hotkeys interface {
	// Listen registers Ctrl+Alt+F12 and returns once the registration is known.
	// press runs on the listener's thread until ctx ends.
	Listen(ctx context.Context, press func()) error
}

type platform struct {
	supported bool
	sys       system
	in        injector
	grab      grabber
	keys      hotkeys
	// logs is the folder of FiveM's own logs, read for game.status.
	logs string
}

const (
	gameClass   = "grcWindow"
	dialogClass = "#32770"
)

// Executable names come from the FiveM sources: the launcher (FiveM.exe), the
// game process (FiveM_bXXXX_GTAProcess.exe) and the subprocesses
// (FiveM_ChromeBrowser, CitizenFX_SubProcess_*.exe such as the crash reporter).
// Only these are ever terminated or sent input.
var (
	fivemExe   = regexp.MustCompile(`(?i)^(fivem(_b\d+)?(_(gtaprocess|gameprocess|chromebrowser|roslauncher|dumpserver))?|citizenfx_subprocess_[a-z]+)\.exe$`)
	gameProcEx = regexp.MustCompile(`(?i)^fivem(_b\d+)?_(gtaprocess|gameprocess)\.exe$`)
)

func isFiveM(exe string) bool { return fivemExe.MatchString(exe) }

// isGameWindow is the identity check run before every injected event.
func isGameWindow(w window) bool {
	if w.Handle == 0 || w.Class == dialogClass || !isFiveM(w.Exe) {
		return false
	}
	return w.Class == gameClass || gameProcEx.MatchString(w.Exe)
}

// findGame returns the game window and the FiveM processes. Crash dialogs are
// reported separately and never selected as the game window.
func findGame(sys system) (procs []process, game *window, crashed bool, err error) {
	procs, game, dialog, err := scanGame(sys)
	return procs, game, dialog != nil, err
}

// fivemTitle matches the titles FiveM gives its error dialogs ("FiveM", "FiveM
// has stopped working", "FiveM Error"...).
var fivemTitle = regexp.MustCompile(`(?i)^(fivem|cfx\.re|citizenfx)\b`)

// scanGame is findGame with the dialog itself. A dialog counts when a FiveM
// process owns it or when FiveM's name opens its title: the fatal error dialogs
// can outlive the processes that raised them, or come from one with another
// name.
func scanGame(sys system) (procs []process, game, dialog *window, err error) {
	all, err := sys.Processes()
	if err != nil {
		return nil, nil, nil, err
	}
	pids := map[uint32]bool{}
	for _, p := range all {
		if isFiveM(p.Name) {
			procs = append(procs, p)
			pids[p.PID] = true
		}
	}
	windows, err := sys.Windows()
	if err != nil {
		return procs, nil, nil, err
	}
	for i := range windows {
		w := windows[i]
		switch {
		case w.Class == dialogClass && (pids[w.PID] || fivemTitle.MatchString(w.Title)):
			if dialog == nil {
				dialog = &windows[i]
			}
		case !pids[w.PID]:
		case isGameWindow(w) && (game == nil || w.Class == gameClass && game.Class != gameClass):
			game = &windows[i]
		}
	}
	return procs, game, dialog, nil
}

func sanitize(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '_'
	}, name)
}
