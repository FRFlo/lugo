//go:build windows

package game

import (
	"testing"
	"unsafe"
)

// These layouts are what SendInput and GetDIBits read. They are checked for the
// pointer size of the build: amd64 and arm64 are 8 bytes, 386 is 4.
func TestWindowsStructLayouts(t *testing.T) {
	ptr := unsafe.Sizeof(uintptr(0))
	union := ptr // the union of INPUT starts at the next pointer aligned offset
	inputSize := uintptr(28)
	if ptr == 8 {
		inputSize = 40
	}
	var k keybdInput
	var m mouseInput
	checks := []struct {
		name      string
		got, want uintptr
	}{
		{"sizeof INPUT (keyboard)", unsafe.Sizeof(k), inputSize},
		{"sizeof INPUT (mouse)", unsafe.Sizeof(m), inputSize},
		{"keyboard wVk", unsafe.Offsetof(k.Vk), union},
		{"keyboard wScan", unsafe.Offsetof(k.Scan), union + 2},
		{"keyboard dwFlags", unsafe.Offsetof(k.Flags), union + 4},
		{"keyboard time", unsafe.Offsetof(k.Time), union + 8},
		{"keyboard dwExtraInfo", unsafe.Offsetof(k.ExtraInfo), union + 8 + ptr},
		{"mouse dx", unsafe.Offsetof(m.DX), union},
		{"mouse mouseData", unsafe.Offsetof(m.MouseData), union + 8},
		{"mouse dwFlags", unsafe.Offsetof(m.Flags), union + 12},
		{"mouse time", unsafe.Offsetof(m.Time), union + 16},
		{"mouse dwExtraInfo", unsafe.Offsetof(m.ExtraInfo), union + 16 + ptr},
		{"sizeof BITMAPINFOHEADER", unsafe.Sizeof(bitmapInfoHeader{}), 40},
		{"sizeof BITMAPINFO", unsafe.Sizeof(bitmapInfo{}), 44},
		{"BITMAPINFOHEADER biBitCount", unsafe.Offsetof(bitmapInfoHeader{}.BitCount), 14},
		{"BITMAPINFOHEADER biCompression", unsafe.Offsetof(bitmapInfoHeader{}.Compression), 16},
		{"sizeof RECT", unsafe.Sizeof(winRect{}), 16},
	}
	if ptr == 8 {
		checks = append(checks, struct {
			name      string
			got, want uintptr
		}{"sizeof MSG", unsafe.Sizeof(winMsg{}), 48})
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}
