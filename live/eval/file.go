package eval

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/FRFlo/lugo/live"
)

type fileArgs struct {
	place
	codeInput
	Path string `json:"path"`
}

func (r *runner) fileAction() live.Action {
	return live.Action{
		Name: "eval.file", Input: json.RawMessage(fileSchema), Timeout: -1,
		Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a fileArgs
			if err := live.Decode(raw, &a); err != nil {
				return nil, err
			}
			t, err := a.resolve(r.env, false)
			if err != nil {
				return nil, err
			}
			if err := a.validate(); err != nil {
				return nil, err
			}
			code, chunk, err := r.readSource(a.Path)
			if err != nil {
				return nil, err
			}
			return r.exec(ctx, "eval.file", t, &a.codeInput, code, chunk, true, "file "+a.Path)
		},
	}
}

// readSource reads a workspace-relative Lua file. The chunk name is the path,
// so that an error in the game maps back to the file.
func (r *runner) readSource(rel string) (code, chunk string, err error) {
	dir := r.env.Workspace.Root()
	if dir == "" {
		return "", "", live.Errorf(live.CodeNotConfigured, "there is no workspace to read the file from")
	}
	clean := filepath.FromSlash(rel)
	if rel == "" || !filepath.IsLocal(clean) {
		return "", "", live.Errorf(live.CodeNotAllowed, "path must be a relative path inside the workspace")
	}
	if !strings.EqualFold(filepath.Ext(clean), ".lua") {
		return "", "", live.Errorf(live.CodeInvalid, "path must name a .lua file")
	}
	// os.Root refuses a symbolic link that leads out of the workspace.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", "", live.Errorf(live.CodeNotConfigured, "cannot open the workspace: %v", err)
	}
	defer root.Close()
	file, err := root.Open(clean)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", "", live.Errorf(live.CodeNotFound, "%s does not exist in the workspace", rel)
	case err != nil:
		return "", "", live.Errorf(live.CodeNotAllowed, "%s cannot be read from the workspace", rel)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", "", live.Errorf(live.CodeInvalid, "%s is not a regular file", rel)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxCode+1))
	if err != nil {
		return "", "", live.Errorf(live.CodeFailed, "cannot read %s: %v", rel, err)
	}
	if len(data) > maxCode {
		return "", "", live.Errorf(live.CodeInvalid, "%s is larger than %d bytes", rel, maxCode)
	}
	return string(data), "@" + filepath.ToSlash(clean), nil
}
