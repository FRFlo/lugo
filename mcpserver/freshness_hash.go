package mcpserver

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// mcpFreshnessSourceHash includes Lua sources and FiveM configuration files in
// the MCP freshness revision. filepath.Walk does not follow directory symlinks;
// explicitly skipping symlink entries also prevents opening linked files.
func mcpFreshnessSourceHash(root string) (string, error) {
	var entries []string
	buffer := make([]byte, 256*1024)
	fileHash := sha256.New()
	var digest [sha256.Size]byte
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		ext := filepath.Ext(path)
		if !strings.EqualFold(ext, ".lua") && !strings.EqualFold(ext, ".cfg") {
			return nil
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		fileHash.Reset()
		for {
			n, readErr := file.Read(buffer)
			if n > 0 {
				_, _ = fileHash.Write(buffer[:n])
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				_ = file.Close()
				return readErr
			}
		}
		if err := file.Close(); err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		entries = append(entries, filepath.ToSlash(rel)+"\x00"+hex.EncodeToString(fileHash.Sum(digest[:0])))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(entries)
	return sourceHash([]byte(strings.Join(entries, "\n"))), nil
}
