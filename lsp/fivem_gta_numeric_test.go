package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAAnimationNumericDiagnostics(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("resource/fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\nclient_script 'client.lua'\n")
	h.writeWorkspaceFile("resource/client.lua", `local speed = 5
TaskPlayAnim(0, 'd', 'a', 8, 8, -1, 0, 0, false, false, false)
TaskPlayAnim(0, 'd', 'a', 8, 8, -1, 0, 1, false, false, false)
TaskPlayAnim(0, 'd', 'a', 8, 8, -1, 0, speed, false, false, false)
TaskPlayAnim(0, 'd', 'a', 8, 8, -1, 0, -0.5, false, false, false)
TaskPlayAnim(0, 'd', 'a', 8, 8, -1, 0, (1.5), false, false, false)
TaskPlayAnim(0, 'd', 'a', 8, 8, -1, 0, 0x2, false, false, false)
TaskPlayAnimAdvanced(0, 'd', 'a', 0, 0, 0, 0, 0, 0, 8, 8, -1, 0, 1.1, 0, 0)
TaskPlayAnimAdvanced(0, 'd', 'a', 0, 0, 0, 0, 0, 0, 8, 8, -1, 0, 1, 0, 0)
do
 local TaskPlayAnim = function(...) end
 TaskPlayAnim(0, 'd', 'a', 8, 8, -1, 0, 2, false, false, false)
end
`)
	h.writeWorkspaceFile("plain.lua", "TaskPlayAnim(0, 'd', 'a', 8, 8, -1, 0, 2, false, false, false)\n")
	h.reindex()
	var lines []uint32
	for _, diag := range h.diagnostics("resource/client.lua") {
		if diag.Code == "fivem-animation-parameter-range" {
			lines = append(lines, diag.Range.Start.Line)
			if !strings.Contains(diag.Message, "between 0.0 and 1.0") {
				t.Errorf("unexpected message: %s", diag.Message)
			}
		}
	}
	want := []uint32{4, 5, 6, 7}
	if len(lines) != len(want) {
		t.Fatalf("diagnostic lines = %v, want %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("diagnostic lines = %v, want %v", lines, want)
			break
		}
	}
	if hasDiagnosticCode(h.diagnostics("plain.lua"), "fivem-animation-parameter-range") {
		t.Fatal("plain Lua unexpectedly received a FiveM native diagnostic")
	}
}
