package game

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// FiveM writes what its loading screen shows to its own log, one line per
// update, from the game process:
//
//	[     58047] [b3407_GTAProce]                32004/ OnConnectionProgress: Verifying game content... (67%)
//	[     68031] [b3407_GTAProce]                28188/ OnConnectionError: DLC files are missing (or corrupted) ...
//
// Nothing else of the log is read or returned.
const (
	progressTail   = 512 << 10
	progressMaxAge = 30 * time.Minute
	messageMax     = 300
)

var (
	connectionLine = regexp.MustCompile(`OnConnection(Progress|Error): (.*)$`)
	logLine        = regexp.MustCompile(`^\[\s*\d+\]`)
	logText        = regexp.MustCompile(`^\[\s*\d+\]\s*\[[^\]]*\]\s*\d+/\s?(.*)$`)
	downloaded     = regexp.MustCompile(`^Downloaded [\d.]+/[\d.]+ [KMGT]?B\b`)
	percentSuffix  = regexp.MustCompile(`\((\d{1,3})%\)\s*$`)
	urlText        = regexp.MustCompile(`(?i)\b(https?|fivem|cfx)://\S+`)
	userPath       = regexp.MustCompile(`(?i)[a-z]:[\\/]+users[\\/]+[^\\/\s]+`)
)

// progressInfo is the last connection step FiveM reported on this computer.
type progressInfo struct {
	// Phase is verifying, downloading, connecting or error.
	Phase   string `json:"phase"`
	Message string `json:"message"`
	Percent *int   `json:"percent,omitempty"`
	// LinesAfter counts the log lines written since: many means FiveM moved on
	// (loaded, or left the loading screen) and the step is history.
	LinesAfter int `json:"linesAfter"`
	// AgeSec is how long ago the log was last written.
	AgeSec int `json:"ageSec"`
}

// readProgress returns the last connection step of the newest FiveM log in
// dir, or nil when there is none written in the last 30 minutes.
func readProgress(dir string, now time.Time) *progressInfo {
	if dir == "" {
		return nil
	}
	path, mod := newestLog(dir)
	if path == "" || now.Sub(mod) > progressMaxAge {
		return nil
	}
	tail, err := readTail(path, progressTail)
	if err != nil {
		return nil
	}
	lines := bytes.Split(bytes.TrimRight(tail, "\r\n"), []byte("\n"))
	after := 0
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimRight(lines[i], "\r")
		match := connectionLine.FindSubmatch(line)
		if match == nil {
			if _, ok := continuation(line); !ok && logLine.Match(line) {
				after++
			}
			continue
		}
		// A message goes on in the lines that follow it: lines without the log
		// prefix, and the download counter, such as "Downloaded 568.04/1114.12
		// MB (51%, 68.1 MB/s)" after "Updating game storage... (51%)".
		text, counter := string(match[2]), ""
		for _, next := range lines[i+1:] {
			next = bytes.TrimRight(next, "\r")
			more, ok := continuation(next)
			switch {
			case !ok:
			case downloaded.MatchString(more):
				// The counter is rewritten as the download goes: keep the last.
				counter = more
				continue
			case more != "":
				text += " " + more
				continue
			default:
				continue
			}
			break
		}
		if counter != "" {
			text += " " + counter
		}
		info := &progressInfo{Message: clean(text), LinesAfter: after, AgeSec: int(now.Sub(mod) / time.Second)}
		if string(match[1]) == "Error" {
			info.Phase = "error"
			return info
		}
		if p := percentSuffix.FindStringSubmatch(string(match[2])); p != nil {
			if n, err := strconv.Atoi(p[1]); err == nil && n <= 100 {
				info.Percent = &n
			}
		}
		switch lower := strings.ToLower(info.Message); {
		case strings.Contains(lower, "verifying"):
			info.Phase = "verifying"
		case strings.Contains(lower, "download"), strings.Contains(lower, "updating game storage"):
			info.Phase = "downloading"
		default:
			info.Phase = "connecting"
		}
		return info
	}
	return nil
}

// continuation returns the text a line adds to the message before it, and
// whether it is such a line.
func continuation(line []byte) (string, bool) {
	if m := logText.FindSubmatch(line); m != nil {
		text := strings.TrimSpace(string(m[1]))
		return text, downloaded.MatchString(text)
	}
	if logLine.Match(line) {
		return "", false
	}
	return strings.TrimSpace(string(line)), true
}

func newestLog(dir string) (string, time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", time.Time{}
	}
	var path string
	var newest time.Time
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if e.IsDir() || !strings.HasPrefix(name, "citizenfx_log") || !strings.HasSuffix(name, ".log") {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().After(newest) {
			path, newest = filepath.Join(dir, e.Name()), info.ModTime()
		}
	}
	return path, newest
}

func readTail(path string, n int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	start := max(info.Size()-n, 0)
	data, err := io.ReadAll(io.NewSectionReader(f, start, info.Size()-start))
	if err != nil {
		return nil, err
	}
	if start > 0 {
		// Drop the partial first line.
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	return data, nil
}

// clean keeps the message readable without what may identify the user: links
// (a server or support address) and the user's folder.
func clean(s string) string {
	s = urlText.ReplaceAllString(s, "[URL]")
	s = userPath.ReplaceAllString(s, "[USER]")
	s = strings.Map(func(r rune) rune {
		if r < 0x20 {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > messageMax {
		s = string(r[:messageMax]) + "…"
	}
	return s
}
