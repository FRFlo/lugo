package server

import (
	"context"
	"net/http"
	"net/url"

	"github.com/FRFlo/lugo/live"
)

// PanelFiles reads and writes the files of a server through a Pterodactyl or
// Pelican panel. Paths are absolute in the server's own file system.
type PanelFiles struct{ panel *pterodactyl }

// PanelEntry is one directory entry.
type PanelEntry struct {
	Name   string
	IsFile bool
}

func NewPanelFiles(config *live.PterodactylConfig) *PanelFiles {
	return &PanelFiles{panel: newPterodactyl(config)}
}

func (f *PanelFiles) List(ctx context.Context, dir string) ([]PanelEntry, error) {
	var out struct {
		Data []struct {
			Attributes struct {
				Name   string `json:"name"`
				IsFile bool   `json:"is_file"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := f.panel.api(ctx, http.MethodGet, "/files/list?directory="+url.QueryEscape(dir), nil, &out); err != nil {
		return nil, err
	}
	entries := make([]PanelEntry, len(out.Data))
	for i, item := range out.Data {
		entries[i] = PanelEntry{Name: item.Attributes.Name, IsFile: item.Attributes.IsFile}
	}
	return entries, nil
}

func (f *PanelFiles) Read(ctx context.Context, name string) ([]byte, error) {
	return f.panel.request(ctx, http.MethodGet, "/files/contents?file="+url.QueryEscape(name), "", nil)
}

// Write replaces a file. The panel creates the missing directories.
func (f *PanelFiles) Write(ctx context.Context, name string, data []byte) error {
	_, err := f.panel.request(ctx, http.MethodPost, "/files/write?file="+url.QueryEscape(name), "text/plain", append([]byte{}, data...))
	return err
}
