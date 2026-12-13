package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestLiveAgentRefusesUnsafeOrIncompleteStart(t *testing.T) {
	token := strings.Repeat("a", 40)
	for name, tc := range map[string]struct {
		args   []string
		token  string
		config string
		want   string
	}{
		"no listen":      {nil, token, "", "usage"},
		"extra argument": {[]string{"--listen", "127.0.0.1:0", "x"}, token, "", "usage"},
		"unknown flag":   {[]string{"--listen", "127.0.0.1:0", "--bogus"}, token, "", "flag provided"},
		"short token":    {[]string{"--listen", "127.0.0.1:0"}, "short", "", "at least 32"},
		"no tls on lan":  {[]string{"--listen", "0.0.0.0:7979"}, token, "", "without TLS"},
		"half tls":       {[]string{"--listen", "127.0.0.1:0", "--tls-cert", "c.pem"}, token, "", "together"},
		"no config":      {[]string{"--listen", "127.0.0.1:0"}, token, "", "LUGO_LIVE_CONFIG"},
		"missing file":   {[]string{"--listen", "127.0.0.1:0"}, token, "/nonexistent/live.json", "LUGO_LIVE_CONFIG"},
	} {
		t.Setenv("LUGO_LIVE_AGENT_TOKEN", tc.token)
		t.Setenv("LUGO_LIVE_CONFIG", tc.config)
		var output bytes.Buffer
		if code := runLiveAgent(context.Background(), tc.args, "en", &output); code == 0 || !strings.Contains(output.String(), tc.want) {
			t.Errorf("%s: code %d, output %q, want %q", name, code, output.String(), tc.want)
		}
		if strings.Contains(output.String(), token) {
			t.Errorf("%s: the token was printed", name)
		}
	}
}
