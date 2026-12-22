//go:build windows

package game

import (
	"errors"
	"image"
	"unsafe"
)

var (
	procGetDC               = user32.NewProc("GetDC")
	procReleaseDC           = user32.NewProc("ReleaseDC")
	procCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBmp = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject        = gdi32.NewProc("SelectObject")
	procBitBlt              = gdi32.NewProc("BitBlt")
	procGetDIBits           = gdi32.NewProc("GetDIBits")
	procDeleteObject        = gdi32.NewProc("DeleteObject")
	procDeleteDC            = gdi32.NewProc("DeleteDC")
)

const (
	srcCopy    = 0x00CC0020
	captureBlt = 0x40000000 // includes layered windows
	maxPixels  = 7680 * 4320
)

type bitmapInfoHeader struct {
	Size          uint32
	Width, Height int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

type winGrab struct{}

// Grab copies the composed desktop, which is what DWM shows for a borderless
// window. An exclusive fullscreen game may give a black frame: the caller
// checks for it.
func (winGrab) Grab(r rect) (*image.RGBA, error) {
	if r.W <= 0 || r.H <= 0 || r.W*r.H > maxPixels {
		return nil, errors.New("invalid capture size")
	}
	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return nil, errors.New("cannot get the screen")
	}
	defer procReleaseDC.Call(0, screen)
	mem, _, _ := procCreateCompatibleDC.Call(screen)
	if mem == 0 {
		return nil, errors.New("cannot create a memory context")
	}
	defer procDeleteDC.Call(mem)
	bmp, _, _ := procCreateCompatibleBmp.Call(screen, uintptr(r.W), uintptr(r.H))
	if bmp == 0 {
		return nil, errors.New("cannot create a bitmap")
	}
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(mem, bmp)
	ok, _, err := procBitBlt.Call(mem, 0, 0, uintptr(r.W), uintptr(r.H), screen, uintptr(r.X), uintptr(r.Y), srcCopy|captureBlt)
	procSelectObject.Call(mem, old) // GetDIBits needs the bitmap deselected
	if ok == 0 {
		return nil, err
	}
	info := bitmapInfo{Header: bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(r.W), Height: -int32(r.H), Planes: 1, BitCount: 32}}
	img := image.NewRGBA(image.Rect(0, 0, r.W, r.H))
	if n, _, err := procGetDIBits.Call(mem, bmp, 0, uintptr(r.H), uintptr(unsafe.Pointer(&img.Pix[0])), uintptr(unsafe.Pointer(&info)), 0); n == 0 {
		return nil, err
	}
	for i := 0; i < len(img.Pix); i += 4 { // BGRA to RGBA
		img.Pix[i], img.Pix[i+2], img.Pix[i+3] = img.Pix[i+2], img.Pix[i], 255
	}
	return img, nil
}
