package game

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Lines as FiveM writes them, from a real log.
const (
	verifying67 = "[     58047] [b3407_GTAProce]                32004/ OnConnectionProgress: Verifying game content... (67%)\r\n"
	verifying75 = "[     67969] [b3407_GTAProce]                28188/ OnConnectionProgress: Verifying game content... (75%)\r\n"
	dlcError    = "[     68031] [b3407_GTAProce]                28188/ OnConnectionError: DLC files are missing (or corrupted) in your game installation. Please update or verify the game using Steam, Epic Games Launcher or Rockstar Games Launcher and try again. See https://aka.cfx.re/example step 4 for more info.\r\n"
	otherLine   = "[     69000] [b3407_GTAProce]                28188/ Loaded C:\\Users\\Someone\\AppData\\Local\\FiveM\\x.rpf\r\n"
)

func writeLog(t *testing.T, dir, name, content string, mod time.Time) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestProgressTellsVerificationFromErrors(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	writeLog(t, dir, "CitizenFX_log_2026-12-20T100000.log", dlcError, now.Add(-10*time.Minute))
	writeLog(t, dir, "CitizenFX_log_2026-12-21T100000.log", verifying67+verifying75, now.Add(-5*time.Second))
	p := readProgress(dir, now)
	if p == nil || p.Phase != "verifying" || p.Percent == nil || *p.Percent != 75 || p.LinesAfter != 0 || p.AgeSec != 5 {
		t.Fatalf("verifying: %+v", p)
	}

	writeLog(t, dir, "CitizenFX_log_2026-12-21T100000.log", verifying67+verifying75+dlcError+otherLine, now)
	p = readProgress(dir, now)
	if p == nil || p.Phase != "error" || p.Percent != nil || p.LinesAfter != 1 || !strings.HasPrefix(p.Message, "DLC files are missing") {
		t.Fatalf("error: %+v", p)
	}
	// Links and anything outside the connection messages stay out.
	if strings.Contains(p.Message, "aka.cfx.re") || !strings.Contains(p.Message, "[URL]") || strings.Contains(p.Message, "Someone") {
		t.Fatalf("message leaks: %q", p.Message)
	}
}

func TestProgressTellsDownloads(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	// As FiveM writes it: the second line of the message has no prefix.
	const updating = "[    394313] [b3407_GTAProce]                32004/ OnConnectionProgress: Updating game storage... (51%)\r\n"
	const want = "Updating game storage... (51%) Downloaded 568.04/1114.12 MB (51%, 68.1 MB/s)"
	for name, counter := range map[string]string{
		// As FiveM writes it.
		"prefixed": "[    394313] [b3407_GTAProce]                32004/ Downloaded 568.04/1114.12 MB (51%, 68.1 MB/s)\r\n",
		"bare":     "Downloaded 568.04/1114.12 MB (51%, 68.1 MB/s)\r\n",
	} {
		writeLog(t, dir, "CitizenFX_log_now.log", verifying75+updating+counter+counter, now)
		p := readProgress(dir, now)
		if p == nil || p.Phase != "downloading" || p.Percent == nil || *p.Percent != 51 || p.LinesAfter != 0 ||
			p.Message != want {
			t.Fatalf("%s: %+v", name, p)
		}
	}
	// Other lines after it still count.
	writeLog(t, dir, "CitizenFX_log_now.log", updating+otherLine+otherLine, now)
	if p := readProgress(dir, now); p == nil || p.LinesAfter != 2 || p.Message != "Updating game storage... (51%)" {
		t.Fatalf("followed by other lines: %+v", p)
	}
}

func TestProgressIgnoresWhatIsNotCurrent(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	if p := readProgress(dir, now); p != nil {
		t.Fatalf("empty folder: %+v", p)
	}
	if p := readProgress(filepath.Join(dir, "missing"), now); p != nil {
		t.Fatalf("missing folder: %+v", p)
	}
	writeLog(t, dir, "CitizenFX_log_old.log", verifying75, now.Add(-2*time.Hour))
	if p := readProgress(dir, now); p != nil {
		t.Fatalf("old log: %+v", p)
	}
	writeLog(t, dir, "CitizenFX_log_new.log", otherLine, now)
	writeLog(t, dir, "notes.log", dlcError, now.Add(time.Second))
	if p := readProgress(dir, now); p != nil {
		t.Fatalf("no connection line: %+v", p)
	}
}

func TestProgressReadsOnlyTheEndOfALongLog(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	filler := strings.Repeat(otherLine, progressTail/len(otherLine)+10)
	writeLog(t, dir, "CitizenFX_log_long.log", dlcError+filler+verifying67, now)
	if p := readProgress(dir, now); p == nil || p.Phase != "verifying" || *p.Percent != 67 {
		t.Fatalf("%+v", p)
	}
	writeLog(t, dir, "CitizenFX_log_long.log", dlcError+filler, now)
	if p := readProgress(dir, now); p != nil {
		t.Fatalf("a line beyond the tail was read: %+v", p)
	}
}

func TestStatusReportsProgress(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.m.p.logs = t.TempDir()
	writeLog(t, r.m.p.logs, "CitizenFX_log_now.log", verifying75, time.Now())
	s, _ := r.call(t, "game.status", `{}`)
	if p := s.(statusResult).Progress; p == nil || p.Phase != "verifying" {
		t.Fatalf("progress = %+v", p)
	}
}
