//go:build !windows

package game

import (
	"context"
	"image"

	"github.com/FRFlo/lugo/live"
)

// unsupported answers every call with the same error: the game is controlled on
// Windows only.
type unsupported struct{}

var errUnsupported = live.Errorf(live.CodeUnsupported, "the game client can only be controlled on Windows")

func newPlatform() platform {
	u := unsupported{}
	return platform{sys: u, in: u, grab: u, keys: u}
}

func (unsupported) Processes() ([]process, error)        { return nil, errUnsupported }
func (unsupported) Windows() ([]window, error)           { return nil, errUnsupported }
func (unsupported) Foreground() (window, error)          { return window{}, errUnsupported }
func (unsupported) Focus(uintptr) error                  { return errUnsupported }
func (unsupported) Client(uintptr) (rect, error)         { return rect{}, errUnsupported }
func (unsupported) Terminate(uint32) error               { return errUnsupported }
func (unsupported) Open(string, string) error            { return errUnsupported }
func (unsupported) Inject(inputEvent) error              { return errUnsupported }
func (unsupported) Grab(rect) (*image.RGBA, error)       { return nil, errUnsupported }
func (unsupported) Listen(context.Context, func()) error { return errUnsupported }
