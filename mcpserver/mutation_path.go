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
		return fmt.Errorf("%s", s.message("mcp.error.path-relative"))
	}
	clean := filepath.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s", s.message("mcp.error.path-escape"))
	}
	root, err := filepath.EvalSymlinks(s.root)
	if err != nil {
		return fmt.Errorf(s.message("mcp.error.resolve-root"), err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return fmt.Errorf(s.message("mcp.error.resolve-root"), err)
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
			return fmt.Errorf(s.message("mcp.error.inspect-mutation"), statErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s", s.message("mcp.error.mutation-symlink"))
		}
	}
	return nil
}
