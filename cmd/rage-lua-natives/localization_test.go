package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestGeneratedNativesKeepUpstreamDocumentationAcrossLocales(t *testing.T) {
	natives := map[string][]nativeRecord{
		"client": {
			{Hash: "0x123", Namespace: "CFX", DocsURL: "https://example.test/", Native: NativeDefinition{Name: "TEST_NATIVE", Description: "Upstream native description.", Apiset: "client"}},
			{Hash: "0x456", Namespace: "CFX", DocsURL: "https://example.test/", Native: NativeDefinition{Name: "NO_DESCRIPTION", Apiset: "client"}},
		},
	}
	var baseline []byte
	for _, locale := range []string{"en", "fr"} {
		t.Setenv("LUGO_MCP_LOCALE", locale)
		dir := t.TempDir()
		if err := writeMergedNatives(dir, natives); err != nil {
			t.Fatal(err)
		}
		generated, err := os.ReadFile(filepath.Join(dir, "natives_client.lua"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(generated, []byte("---Upstream native description.")) || !bytes.Contains(generated, []byte("---This native does not have an official description.")) {
			t.Fatalf("%s: generated native documentation changed: %s", locale, generated)
		}
		if baseline != nil && !bytes.Equal(generated, baseline) {
			t.Fatalf("%s: generated native file differs from English", locale)
		}
		baseline = generated
	}
}
