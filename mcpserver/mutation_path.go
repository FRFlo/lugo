package mcpserver

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// rejectSymlinkMutationPath rejects symlink aliases in a user supplied path
// before a mutating operation resolves it. The configured workspace root may
// itself be a symlink; that root is resolved once and treated as the boundary.
func (s *server) rejectSymlinkMutationPath(name string) error {
	if filepath.IsAbs(name) || strings.TrimSpace(name) == "" {
		return fmt.Errorf("path must be a non-empty workspace-relative path")
	}
	clean := filepath.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path escapes workspace root")
	}
	root, err := filepath.EvalSymlinks(s.root)
	if err != nil {
		return fmt.Errorf("cannot resolve workspace root: %w", err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("cannot resolve workspace root: %w", err)
	}
	current := root
	for _, part := range strings.Split(clean, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		info, statErr := os.Lstat(current)
		if os.IsNotExist(statErr) {
			return nil
		}
		if statErr != nil {
			return fmt.Errorf("inspect mutation path: %w", statErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("mutation path must not contain symbolic links")
		}
	}
	return nil
}
