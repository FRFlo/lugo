package game

import (
	"encoding/binary"
	"errors"
	"io"
)

// aviWriter writes a Motion JPEG AVI: every frame is a JPEG image, so the video
// needs no encoder and plays in common players. The header has a fixed size,
// which lets Close patch the totals in place.
type aviWriter struct {
	w             io.WriteSeeker
	width, height int
	fps           int
	maxBytes      int64
	size          int64 // bytes written so far
	index         []aviEntry
	biggest       uint32
}

type aviEntry struct{ offset, size uint32 }

var errAVIFull = errors.New("the video reached its size limit")

// Offsets of the fields patched when the video ends.
const (
	aviRIFFSize    = 4
	aviTotalFrames = 48
	aviBuffer      = 60
	aviStreamLen   = 140
	aviStreamBuf   = 144
	aviMoviSize    = 216
	aviMoviTag     = 220 // chunk offsets of idx1 are relative to it
	aviHeaderEnd   = 224
)

func newAVIWriter(w io.WriteSeeker, width, height, fps int, maxBytes int64) (*aviWriter, error) {
	a := &aviWriter{w: w, width: width, height: height, fps: fps, maxBytes: maxBytes}
	head := make([]byte, 0, aviHeaderEnd)
	u32 := func(v ...uint32) {
		for _, x := range v {
			head = binary.LittleEndian.AppendUint32(head, x)
		}
	}
	tag := func(s string) { head = append(head, s...) }
	tag("RIFF")
	u32(0)
	tag("AVI LIST")
	u32(192)
	tag("hdrlavih")
	u32(56, uint32(1_000_000/fps), 0, 0, 0x10, 0, 0, 1, 0, uint32(width), uint32(height), 0, 0, 0, 0)
	tag("LIST")
	u32(116)
	tag("strlstrh")
	u32(56)
	tag("vidsMJPG")
	u32(0, 0, 0, 1, uint32(fps), 0, 0, 0, 0xFFFFFFFF, 0, 0, uint32(width)|uint32(height)<<16)
	tag("strf")
	u32(40, 40, uint32(width), uint32(height), 1<<16|24)
	tag("MJPG")
	u32(uint32(width*height*3), 0, 0, 0, 0)
	tag("LIST")
	u32(4)
	tag("movi")
	if len(head) != aviHeaderEnd {
		return nil, errors.New("avi header layout")
	}
	a.size = int64(len(head))
	_, err := w.Write(head)
	return a, err
}

// Add appends one JPEG frame.
func (a *aviWriter) Add(jpeg []byte) error {
	padded := int64(len(jpeg) + len(jpeg)&1)
	if a.size+8+padded+int64(16*(len(a.index)+1))+8 > a.maxBytes {
		return errAVIFull
	}
	chunk := append([]byte("00dc"), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(chunk[4:], uint32(len(jpeg)))
	chunk = append(chunk, jpeg...)
	if len(jpeg)&1 == 1 {
		chunk = append(chunk, 0)
	}
	if _, err := a.w.Write(chunk); err != nil {
		return err
	}
	a.index = append(a.index, aviEntry{uint32(a.size - aviMoviTag), uint32(len(jpeg))})
	a.size += int64(len(chunk))
	a.biggest = max(a.biggest, uint32(len(jpeg)))
	return nil
}

func (a *aviWriter) Frames() int { return len(a.index) }

// Close writes the index and the totals.
func (a *aviWriter) Close() error {
	idx := make([]byte, 0, 8+16*len(a.index))
	idx = append(idx, "idx1"...)
	idx = binary.LittleEndian.AppendUint32(idx, uint32(16*len(a.index)))
	for _, e := range a.index {
		idx = append(idx, "00dc"...)
		idx = binary.LittleEndian.AppendUint32(idx, 0x10) // key frame
		idx = binary.LittleEndian.AppendUint32(idx, e.offset)
		idx = binary.LittleEndian.AppendUint32(idx, e.size)
	}
	if _, err := a.w.Write(idx); err != nil {
		return err
	}
	moviEnd := a.size
	a.size += int64(len(idx))
	for off, v := range map[int64]uint32{
		aviRIFFSize:    uint32(a.size - 8),
		aviTotalFrames: uint32(len(a.index)),
		aviBuffer:      a.biggest,
		aviStreamLen:   uint32(len(a.index)),
		aviStreamBuf:   a.biggest,
		aviMoviSize:    uint32(moviEnd - aviMoviTag),
	} {
		if _, err := a.w.Seek(off, io.SeekStart); err != nil {
			return err
		}
		if _, err := a.w.Write(binary.LittleEndian.AppendUint32(nil, v)); err != nil {
			return err
		}
	}
	return nil
}
