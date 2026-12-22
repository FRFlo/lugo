package game

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// FiveM's DevCon server (components/devcon/src/DevConServer.cpp) speaks a
// subset of Valve's VConsole2 protocol. Every frame starts with
//
//	magic   4 bytes ("PPCR", "AINF", "CHAN", "CVAR", "PRNT", "CMND")
//	version uint16 big endian, always 211
//	length  uint32 big endian, the size of the whole frame including this header
//
// and, except for CHAN, continues with a uint16 that is always zero. Hashes are
// written in the host's order (little endian). The server reads each TCP chunk
// as one message, so a client must send every frame in a single write.
const (
	devconVersion  = 211
	devconHeader   = 12
	maxFrame       = 256 << 10
	maxCommandLine = 1000
	maxChannelName = 30
)

var errProtocol = errors.New("malformed devcon frame")

type devconMessage struct {
	kind     string
	app      string            // AINF: application name
	channels map[uint32]string // CHAN: hash to name, the complete list
	command  string            // CVAR: the registered command or variable
	hash     uint32            // PRNT: channel hash
	text     string            // PRNT
}

// encodeFrame builds a client frame: header, the zero uint16, then body.
func encodeFrame(magic string, body []byte) []byte {
	frame := make([]byte, devconHeader, devconHeader+len(body))
	copy(frame, magic)
	binary.BigEndian.PutUint16(frame[4:], devconVersion)
	binary.BigEndian.PutUint32(frame[6:], uint32(devconHeader+len(body)))
	return append(frame, body...)
}

func encodeCommand(command string) []byte {
	return encodeFrame("CMND", append([]byte(command), 0))
}

// readFrame reads one whole frame whatever the way TCP split or merged it.
func readFrame(r *bufio.Reader) (devconMessage, error) {
	head, err := r.Peek(10)
	if err != nil {
		return devconMessage{}, err
	}
	length := int(binary.BigEndian.Uint32(head[6:]))
	if binary.BigEndian.Uint16(head[4:]) != devconVersion || length < 10 || length > maxFrame {
		return devconMessage{}, fmt.Errorf("%w: version %d, length %d", errProtocol, binary.BigEndian.Uint16(head[4:]), length)
	}
	frame := make([]byte, length)
	if _, err := io.ReadFull(r, frame); err != nil {
		return devconMessage{}, err
	}
	return decodeFrame(frame)
}

func decodeFrame(frame []byte) (devconMessage, error) {
	msg := devconMessage{kind: string(frame[:4])}
	switch msg.kind {
	case "AINF":
		// hash, two zero words, then the 32 byte game name and 32 byte app name.
		if len(frame) < 12+12+64 {
			return msg, errProtocol
		}
		msg.app = cString(frame[12+12+32 : 12+12+64])
	case "CHAN":
		if len(frame) < 14 {
			return msg, errProtocol
		}
		count := int(binary.BigEndian.Uint32(frame[10:]))
		const entry = 58 // hash, 5 words, 30 byte name, 1 word
		if count < 0 || count > (len(frame)-14)/entry {
			return msg, fmt.Errorf("%w: %d channels do not fit", errProtocol, count)
		}
		msg.channels = make(map[uint32]string, count)
		for i := 0; i < count; i++ {
			e := frame[14+i*entry:]
			msg.channels[binary.LittleEndian.Uint32(e)] = cString(e[24 : 24+maxChannelName])
		}
	case "CVAR":
		if len(frame) < 12+64 {
			return msg, errProtocol
		}
		msg.command = cString(frame[12 : 12+64])
	case "PRNT":
		// channel hash, 24 unused bytes, then the NUL terminated text.
		if len(frame) < 40 {
			return msg, errProtocol
		}
		msg.hash = binary.LittleEndian.Uint32(frame[12:])
		msg.text = cString(frame[40:])
	}
	return msg, nil
}

func cString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return strings.ToValidUTF8(string(b), "")
}

// devconSession is one TCP connection to the game's console.
type devconSession struct {
	conn net.Conn
	r    *bufio.Reader
	wmu  sync.Mutex
	done chan struct{}
	once sync.Once
}

// dialDevCon connects and sends the PPCR handshake that makes the game stream
// its console.
func dialDevCon(ctx context.Context, address string) (*devconSession, error) {
	dialer := net.Dialer{Timeout: 2 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	s := &devconSession{conn: conn, r: bufio.NewReader(conn), done: make(chan struct{})}
	if err := s.write(encodeFrame("PPCR", nil)); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *devconSession) write(frame []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err := s.conn.Write(frame)
	return err
}

func (s *devconSession) send(command string) error { return s.write(encodeCommand(command)) }

func (s *devconSession) close() {
	s.once.Do(func() {
		close(s.done)
		s.conn.Close()
	})
}

// messages decodes frames on a goroutine so that the consumer can also react
// to silence. The channel closes with the connection; err then holds why.
func (s *devconSession) messages() (<-chan devconMessage, func() error) {
	out := make(chan devconMessage, 64)
	var failure error
	go func() {
		defer close(out)
		for {
			msg, err := readFrame(s.r)
			if err != nil {
				failure = err
				return
			}
			select {
			case out <- msg:
			case <-s.done:
				return
			}
		}
	}()
	return out, func() error { return failure }
}
