package game

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/FRFlo/lugo/live"
)

// The builders below follow DevConServer.cpp field by field and share no code
// with the decoder: header 'magic, uint16 211 and uint32 length, both big
// endian', hashes in host (little endian) order.

func hash(s string) uint32 { // Jenkins one-at-a-time on the lower case name
	var h uint32
	for _, c := range []byte(strings.ToLower(s)) {
		h += uint32(c)
		h += h << 10
		h ^= h >> 6
	}
	h += h << 3
	h ^= h >> 11
	h += h << 15
	return h
}

func be16(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
func be32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
func le32(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }

func fixed(s string, n int) []byte {
	b := make([]byte, n)
	copy(b, s)
	return b
}

func cat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func serverAINF(cmdline string) []byte {
	return cat([]byte("AINF"), be16(211), be32(uint32(len(cmdline)+1+97)), be16(0), le32(0xEFF8A1A), le32(0), le32(0x321F0C00),
		fixed("CitizenFX", 32), fixed("CitizenFX", 32), []byte{0xFF}, be32(8), be32(uint32(len(cmdline)+1)), []byte(cmdline+"\x00"))
}

func serverCHAN(names ...string) []byte {
	out := cat([]byte("CHAN"), be16(211), be32(uint32(14+58*len(names))), be32(uint32(len(names))))
	for _, n := range names {
		out = cat(out, le32(hash(n)), le32(0), le32(0), be32(2), be32(2), le32(0), fixed(n, 30), be32(1))
	}
	return out
}

func serverCVAR(name string) []byte {
	return cat([]byte("CVAR"), be16(211), be32(93), be16(0), fixed(name, 64), le32(0), be32(0), be32(0), be32(0), []byte{0x11})
}

func serverPRNT(channel, text string) []byte {
	return cat([]byte("PRNT"), be16(211), be32(uint32(40+1+len(text))), be16(0), le32(hash(channel)), make([]byte, 24), []byte(text+"\x00"))
}

func TestDecodeFramesWhateverTheTCPChunks(t *testing.T) {
	stream := cat(serverAINF(`FiveM.exe -cl2`), serverCHAN("Any", "script:garage"), serverCVAR("quit"), serverPRNT("script:garage", "hello\n"))
	readers := map[string]io.Reader{
		"one byte at a time": iotest.OneByteReader(bytes.NewReader(stream)),
		"all merged":         bytes.NewReader(stream),
		"half reads":         iotest.HalfReader(bytes.NewReader(stream)),
	}
	for name, source := range readers {
		r := bufio.NewReaderSize(source, 16)
		var got []devconMessage
		for {
			msg, err := readFrame(r)
			if err != nil {
				if err != io.EOF {
					t.Fatalf("%s: %v", name, err)
				}
				break
			}
			got = append(got, msg)
		}
		if len(got) != 4 || got[0].app != "CitizenFX" || got[1].channels[hash("script:garage")] != "script:garage" || len(got[1].channels) != 2 ||
			got[2].command != "quit" || got[3].hash != hash("script:garage") || got[3].text != "hello\n" {
			t.Fatalf("%s: messages = %+v", name, got)
		}
	}
}

func TestDecodeRejectsMalformedFrames(t *testing.T) {
	huge := cat([]byte("PRNT"), be16(211), be32(maxFrame+1))
	short := cat([]byte("PRNT"), be16(211), be32(4))
	wrongVersion := cat([]byte("PRNT"), be16(7), be32(12), be16(0))
	manyChannels := cat([]byte("CHAN"), be16(211), be32(14), be32(1<<30))
	truncatedPRNT := cat([]byte("PRNT"), be16(211), be32(20), be16(0), make([]byte, 8))
	for name, frame := range map[string][]byte{"huge": huge, "short": short, "version": wrongVersion, "channel count": manyChannels, "truncated PRNT": truncatedPRNT} {
		if _, err := readFrame(bufio.NewReader(bytes.NewReader(frame))); !errors.Is(err, errProtocol) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	whole := serverPRNT("Any", "text")
	if _, err := readFrame(bufio.NewReader(bytes.NewReader(whole[:len(whole)-3]))); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("cut frame: err = %v", err)
	}
}

func TestClientFramesFollowTheServerParser(t *testing.T) {
	// DevConServer.cpp: the first four bytes select the handler, the command
	// is what follows the 12 byte header minus its last byte, which must be NUL.
	if hello := encodeFrame("PPCR", nil); string(hello[:4]) != "PPCR" || binary.LittleEndian.Uint32(hello) != 0x52435050 || len(hello) != 12 {
		t.Fatalf("handshake = %x", hello)
	}
	cmd := encodeCommand("echo hi")
	if binary.LittleEndian.Uint32(cmd) != 0x444E4D43 || binary.BigEndian.Uint16(cmd[4:]) != 211 || int(binary.BigEndian.Uint32(cmd[6:])) != len(cmd) {
		t.Fatalf("command header = %x", cmd[:12])
	}
	payload := cmd[12:]
	if string(payload[:len(payload)-1]) != "echo hi" || payload[len(payload)-1] != 0 {
		t.Fatalf("payload = %q", payload)
	}
}

// fakeDevCon is the server side of the console.
type fakeDevCon struct {
	ln       net.Listener
	mu       sync.Mutex
	conns    []net.Conn
	commands chan string
	// onCommand runs for every command, with the connection to answer on.
	onCommand func(conn net.Conn, command string)
	// greetDelay postpones the answer to the handshake.
	greetDelay time.Duration
	// order records "ainf" and "cmnd:<text>" events.
	order []string
	// garbage makes the server answer the handshake with an invalid frame.
	garbage bool
}

func startDevCon(t *testing.T) *fakeDevCon {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeDevCon{ln: ln, commands: make(chan string, 16)}
	t.Cleanup(func() { s.close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

func (s *fakeDevCon) addr() string { return s.ln.Addr().String() }

func (s *fakeDevCon) close() {
	s.ln.Close()
	s.dropAll()
}

func (s *fakeDevCon) conn() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

func (s *fakeDevCon) dropAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.Close()
	}
	s.conns = nil
}

func (s *fakeDevCon) record(event string) {
	s.mu.Lock()
	s.order = append(s.order, event)
	s.mu.Unlock()
}

func (s *fakeDevCon) serve(conn net.Conn) {
	defer conn.Close()
	buf := make([]byte, 4096)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return
		}
		// The real server looks at the first four bytes of every chunk only.
		switch string(buf[:min(n, 4)]) {
		case "PPCR":
			time.Sleep(s.greetDelay)
			if s.garbage {
				conn.Write(cat([]byte("PRNT"), be16(1), be32(0xFFFFFFFF)))
				return
			}
			s.mu.Lock()
			s.order = append(s.order, "ainf")
			// AINF and CHAN may reach the client merged, the rest in pieces.
			conn.Write(cat(serverAINF("FiveM.exe"), serverCHAN("Any", "script:garage")))
			conn.Write(serverCVAR("echo"))
			conn.Write(serverCVAR("quit"))
			s.conns = append(s.conns, conn)
			s.mu.Unlock()
		case "CMND":
			text := string(buf[12 : n-1])
			s.record("cmnd:" + text)
			s.commands <- text
			if s.onCommand != nil {
				s.onCommand(conn, text)
			}
		}
	}
}

func (s *fakeDevCon) print(channel, text string) {
	for deadline := time.Now().Add(time.Second); s.conn() == 0 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		frame := serverPRNT(channel, text)
		// Split in two writes, in the middle of the header.
		c.Write(frame[:5])
		time.Sleep(time.Millisecond)
		c.Write(frame[5:])
	}
}

func newTestConsole(addr string) (*gameConsole, *live.Timeline) {
	timeline := live.NewTimeline()
	env := &live.Env{Timeline: timeline, Workspace: fakeWorkspace{}}
	c := newGameConsole(env, "me", addr)
	c.retry = 10 * time.Millisecond
	return c, timeline
}

func waitEntry(t *testing.T, timeline *live.Timeline, cursor uint64, match live.Match) live.Entry {
	t.Helper()
	predicate, _ := match.Compile()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	entry, err := timeline.Wait(ctx, cursor, predicate)
	if err != nil {
		t.Fatalf("no entry %+v: %v", match, err)
	}
	return entry
}

func TestBackgroundReaderFeedsTheTimeline(t *testing.T) {
	server := startDevCon(t)
	c, timeline := newTestConsole(server.addr())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.run(ctx)
	waitEntry(t, timeline, 0, live.Match{Kind: live.KindState, Contains: "connected"})
	server.print("script:garage", "^2engine started^7\n")
	entry := waitEntry(t, timeline, 0, live.Match{Contains: "engine started"})
	if entry.Source != live.SourceClient || entry.Client != "me" || entry.Kind != live.KindLog || entry.Name != "script:garage" || entry.Resource != "garage" {
		t.Fatalf("entry = %+v", entry)
	}
	// A script error holds its stack until the console goes quiet.
	server.print("script:garage", "SCRIPT ERROR: @garage/client/main.lua:12: attempt to index a nil value\n")
	server.print("script:garage", "> fn (@garage/client/main.lua:12)\n")
	entry = waitEntry(t, timeline, 0, live.Match{Kind: live.KindError})
	if entry.Client != "me" || entry.Source != live.SourceClient || entry.Resource != "garage" || entry.Line != 12 || !strings.Contains(string(entry.Data), "stack") {
		t.Fatalf("error entry = %+v data=%s", entry, entry.Data)
	}
}

func TestReaderReconnectsAfterTheGameRestarts(t *testing.T) {
	server := startDevCon(t)
	c, timeline := newTestConsole(server.addr())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.run(ctx)
	first := waitEntry(t, timeline, 0, live.Match{Contains: "game console connected"})
	for server.conn() == 0 {
		time.Sleep(time.Millisecond)
	}
	server.dropAll()
	gone := waitEntry(t, timeline, first.Seq, live.Match{Contains: "disconnected"})
	waitEntry(t, timeline, gone.Seq, live.Match{Contains: "game console connected"})
	server.print("Any", "back again\n")
	waitEntry(t, timeline, gone.Seq, live.Match{Contains: "back again"})
}

func TestReaderIsSilentWhileTheGameIsDown(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	c, timeline := newTestConsole(addr)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	c.run(ctx)
	if n := timeline.Cursor(); n != 0 {
		t.Fatalf("%d entries recorded while the game is down", n)
	}
}

func TestMalformedFrameEndsTheSessionAndReconnects(t *testing.T) {
	server := startDevCon(t)
	server.garbage = true
	c, timeline := newTestConsole(server.addr())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.run(ctx)
	first := waitEntry(t, timeline, 0, live.Match{Contains: "game console disconnected"})
	waitEntry(t, timeline, first.Seq, live.Match{Contains: "game console disconnected"}) // it tried again
}

func TestCommandReturnsTheOutputOfTheWindow(t *testing.T) {
	for _, background := range []bool{false, true} {
		server := startDevCon(t)
		server.onCommand = func(_ net.Conn, command string) {
			if command == "echo hi" {
				server.print("Any", "hi there\n")
			}
		}
		c, timeline := newTestConsole(server.addr())
		if background {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go c.run(ctx)
			waitEntry(t, timeline, 0, live.Match{Contains: "game console connected"})
		}
		// An unrelated line printed before must not be part of the output.
		server.print("Any", "old news\n")
		time.Sleep(20 * time.Millisecond)
		out, known, err := c.execute(context.Background(), "echo hi", 300*time.Millisecond)
		if err != nil {
			t.Fatalf("background=%v: %v", background, err)
		}
		if len(out) != 1 || out[0].Text != "hi there" || !known {
			t.Fatalf("background=%v: out = %+v known=%v", background, out, known)
		}
		if _, known, _ := c.execute(context.Background(), "nosuchcommand", 20*time.Millisecond); known {
			t.Fatalf("background=%v: an unknown command was reported as known", background)
		}
	}
}

func TestOneShotWaitsForTheHandshakeAnswer(t *testing.T) {
	server := startDevCon(t)
	server.greetDelay = 80 * time.Millisecond
	c, _ := newTestConsole(server.addr())
	if err := c.send(context.Background(), "quit"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-server.commands:
		if got != "quit" {
			t.Fatalf("command = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("the command never arrived")
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.order) != 2 || server.order[0] != "ainf" {
		t.Fatalf("order = %v", server.order)
	}
}

func TestCommandWithoutGame(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	c, _ := newTestConsole(addr)
	_, _, err := c.execute(context.Background(), "echo", 10*time.Millisecond)
	if code(err) != live.CodeUnavailable {
		t.Fatalf("err = %v", err)
	}
}

func TestCommandRefusals(t *testing.T) {
	server := startDevCon(t)
	r := newRig(t, server.addr())
	for name, args := range map[string]string{
		"two commands": `{"command":"echo a; quit"}`,
		"newline":      `{"command":"echo a\nquit"}`,
		"empty":        `{"command":"  "}`,
		"too long":     `{"command":"` + strings.Repeat("a", 1001) + `"}`,
		"wait":         `{"command":"echo","waitMs":99999}`,
	} {
		if _, err := r.call(t, "game.command", args); code(err) != live.CodeInvalid {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := r.call(t, "game.command", `{"command":"LoadLib evil.dll"}`); code(err) != live.CodeNotAllowed {
		t.Errorf("loadlib: err = %v", err)
	}
	if len(server.commands) != 0 {
		t.Fatal("a refused command was sent")
	}
}

func TestLogsReturnTheLatestEntriesOfTheClientOnly(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	add := func(e live.Entry) { r.env.Timeline.Append(e) }
	for _, text := range []string{"one", "two", "three"} {
		add(live.Entry{Source: live.SourceClient, Client: "me", Kind: live.KindLog, Text: text})
	}
	add(live.Entry{Source: live.SourceClient, Client: "me", Kind: live.KindError, Text: "boom"})
	add(live.Entry{Source: live.SourceClient, Client: "other", Kind: live.KindLog, Text: "not mine"})
	add(live.Entry{Source: live.SourceServer, Kind: live.KindLog, Text: "server"})
	add(live.Entry{Source: live.SourceClient, Client: "me", Kind: live.KindState, Text: "console connected"})
	result, err := r.call(t, "game.logs", `{"limit":2}`)
	if err != nil {
		t.Fatal(err)
	}
	entries := result.(map[string]any)["entries"].([]live.Entry)
	if len(entries) != 2 || entries[0].Text != "three" || entries[1].Text != "boom" {
		t.Fatalf("entries = %+v", entries)
	}
	cursor := result.(map[string]any)["cursor"].(uint64)
	add(live.Entry{Source: live.SourceClient, Client: "me", Kind: live.KindLog, Text: "four"})
	result, _ = r.call(t, "game.logs", `{"cursor":`+itoa(cursor)+`,"errorsOnly":false}`)
	if entries = result.(map[string]any)["entries"].([]live.Entry); len(entries) != 1 || entries[0].Text != "four" {
		t.Fatalf("after cursor: %+v", entries)
	}
	result, _ = r.call(t, "game.logs", `{"errorsOnly":true}`)
	if entries = result.(map[string]any)["entries"].([]live.Entry); len(entries) != 1 || entries[0].Text != "boom" {
		t.Fatalf("errors: %+v", entries)
	}
}

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }
