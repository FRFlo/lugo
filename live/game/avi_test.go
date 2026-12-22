package game

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type aviInfo struct {
	frames, width, height, fps int
	jpegs                      [][]byte
}

// parseAVI walks the RIFF structure and checks every size on the way.
func parseAVI(t *testing.T, data []byte) aviInfo {
	t.Helper()
	u32 := func(off int) int { return int(binary.LittleEndian.Uint32(data[off:])) }
	tag := func(off int) string { return string(data[off : off+4]) }
	fail := func(format string, args ...any) { t.Helper(); t.Fatalf(format, args...) }
	if tag(0) != "RIFF" || tag(8) != "AVI " || u32(4) != len(data)-8 {
		fail("bad RIFF header: %q size %d of %d", tag(0), u32(4), len(data))
	}
	if tag(12) != "LIST" || tag(20) != "hdrl" || tag(24) != "avih" || u32(28) != 56 || u32(16) != 192 {
		fail("bad hdrl")
	}
	var info aviInfo
	info.frames, info.width, info.height = u32(48), u32(64), u32(68)
	info.fps = 1_000_000 / u32(32)
	if tag(88) != "LIST" || tag(96) != "strl" || u32(92) != 116 || tag(100) != "strh" || tag(108) != "vids" || tag(112) != "MJPG" || u32(140) != info.frames || u32(132) != info.fps {
		fail("bad strl")
	}
	if tag(164) != "strf" || u32(168) != 40 || tag(188) != "MJPG" || u32(176) != info.width || u32(180) != info.height {
		fail("bad strf")
	}
	if tag(212) != "LIST" || tag(220) != "movi" {
		fail("bad movi")
	}
	moviEnd := 216 + 4 + u32(216)
	off := 224
	for off < moviEnd {
		size := u32(off + 4)
		if tag(off) != "00dc" || data[off+8] != 0xFF {
			fail("chunk at %d is %q", off, tag(off))
		}
		info.jpegs = append(info.jpegs, data[off+8:off+8+size])
		off += 8 + size + size&1
	}
	if off != moviEnd || tag(moviEnd) != "idx1" || u32(moviEnd+4) != 16*len(info.jpegs) || moviEnd+8+16*len(info.jpegs) != len(data) {
		fail("bad idx1 after movi ending at %d", moviEnd)
	}
	if len(info.jpegs) != info.frames {
		fail("%d chunks, header says %d", len(info.jpegs), info.frames)
	}
	for n := range info.jpegs {
		e := moviEnd + 8 + 16*n
		start := 220 + u32(e+8)
		if tag(e) != "00dc" || u32(e+4) != 0x10 || tag(start) != "00dc" || u32(e+12) != len(info.jpegs[n]) {
			fail("index entry %d is wrong", n)
		}
	}
	return info
}

func TestAVIWriterStructure(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "v.avi"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	w, err := newAVIWriter(file, 64, 32, 5, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	// An odd length exercises the padding byte.
	frames := [][]byte{append([]byte{0xFF, 0xD8}, bytes.Repeat([]byte{1}, 11)...), append([]byte{0xFF, 0xD8}, bytes.Repeat([]byte{2}, 20)...)}
	for _, f := range frames {
		if err := w.Add(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(file.Name())
	info := parseAVI(t, data)
	if info.frames != 2 || info.width != 64 || info.height != 32 || info.fps != 5 || !bytes.Equal(info.jpegs[0], frames[0]) || !bytes.Equal(info.jpegs[1], frames[1]) {
		t.Fatalf("info = %+v", info)
	}
}

func TestAVIWriterEmptyAndBounded(t *testing.T) {
	file, _ := os.Create(filepath.Join(t.TempDir(), "v.avi"))
	defer file.Close()
	w, _ := newAVIWriter(file, 16, 16, 1, 224+8+40+16+8)
	if err := w.Add(bytes.Repeat([]byte{0xFF}, 40)); err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte{0xFF, 0xD8}); !errors.Is(err, errAVIFull) {
		t.Fatalf("second frame: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(file.Name())
	if info := parseAVI(t, data); info.frames != 1 {
		t.Fatalf("frames = %d", info.frames)
	}
}
