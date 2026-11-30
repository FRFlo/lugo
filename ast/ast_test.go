package ast_test

import (
	"testing"

	"github.com/FRFlo/lugo/ast"
	"github.com/FRFlo/lugo/parser"
)

func TestTree_PositionAndOffset(t *testing.T) {
	// 0123 4567 89
	// abc\n def\n g
	input := []byte("abc\ndef\ng")
	tree := ast.NewTree(input)

	tests := []struct {
		offset      uint32
		expectedLn  uint32
		expectedCol uint32
	}{
		{0, 0, 0}, // 'a'
		{2, 0, 2}, // 'c'
		{3, 0, 3}, // '\n'
		{4, 1, 0}, // 'd'
		{7, 1, 3}, // '\n'
		{8, 2, 0}, // 'g'
	}

	for _, tt := range tests {
		line, col := tree.Position(tt.offset)
		if line != tt.expectedLn || col != tt.expectedCol {
			t.Fatalf("Position(%d): expected %d:%d, got %d:%d", tt.offset, tt.expectedLn, tt.expectedCol, line, col)
		}

		offset := tree.Offset(tt.expectedLn, tt.expectedCol)
		if offset != tt.offset {
			t.Fatalf("Offset(%d, %d): expected %d, got %d", tt.expectedLn, tt.expectedCol, tt.offset, offset)
		}
	}

	// Out of bounds check
	outLine, _ := tree.Position(999)
	if outLine != 2 {
		t.Fatalf("Out of bounds Position should clamp to last line, got %d", outLine)
	}

	outOffset := tree.Offset(99, 99)
	if outOffset != uint32(len(input)) {
		t.Fatalf("Out of bounds Offset should clamp to EOF (%d), got %d", len(input), outOffset)
	}
}

func TestTree_PositionEncodings(t *testing.T) {
	// The emoji occupies 4 UTF-8 bytes, one UTF-32 scalar, and two UTF-16
	// code units.
	for _, tt := range []struct {
		encoding string
		column   uint32
	}{
		{encoding: "utf-8", column: 5},
		{encoding: "utf-16", column: 3},
		{encoding: "utf-32", column: 2},
	} {
		t.Run(tt.encoding, func(t *testing.T) {
			tree := ast.NewTree([]byte("a🙂b"))
			tree.SetPositionEncoding(tt.encoding)

			_, got := tree.Position(5)
			if got != tt.column {
				t.Fatalf("Position() column = %d, want %d", got, tt.column)
			}
			if gotOffset := tree.Offset(0, tt.column); gotOffset != 5 {
				t.Fatalf("Offset() = %d, want 5", gotOffset)
			}
		})
	}
}

func TestTree_CRLFPositionsRespectPositionEncoding(t *testing.T) {
	// The CRLF terminator is not part of the line's character count.
	input := []byte("a🙂b\r\nz")
	for _, tt := range []struct {
		encoding string
		endCol   uint32
	}{
		{encoding: "utf-8", endCol: 6},
		{encoding: "utf-16", endCol: 4},
		{encoding: "utf-32", endCol: 3},
	} {
		t.Run(tt.encoding, func(t *testing.T) {
			tree := ast.NewTree(input)
			tree.SetPositionEncoding(tt.encoding)

			for _, offset := range []uint32{6, 7} { // Before CR and before LF.
				line, col := tree.Position(offset)
				if line != 0 || col != tt.endCol {
					t.Errorf("Position(%d) = %d:%d, want 0:%d", offset, line, col, tt.endCol)
				}
			}
			if got := tree.Offset(0, tt.endCol); got != 6 {
				t.Errorf("Offset(0, %d) = %d, want byte offset 6 before CR", tt.endCol, got)
			}
			if got := tree.Offset(0, tt.endCol+10); got != 6 {
				t.Errorf("Offset past line end = %d, want byte offset 6 before CR", got)
			}
			if line, col := tree.Position(8); line != 1 || col != 0 {
				t.Errorf("Position(start of next line) = %d:%d, want 1:0", line, col)
			}
		})
	}
}

func TestTree_NodeAt(t *testing.T) {
	input := []byte("local a = 1\nprint(a)")
	tree := ast.NewTree(input)
	p := parser.New(input, tree, 0)
	p.Parse()

	// 'a' is at offset 6
	nodeID := tree.NodeAt(6)
	if nodeID == ast.InvalidNode {
		t.Fatalf("Expected valid node at offset 6, got InvalidNode")
	}

	node := tree.Nodes[nodeID]
	if node.Kind != ast.KindIdent || string(tree.Source[node.Start:node.End]) != "a" {
		t.Fatalf("Expected identifier 'a', got %v", node.Kind)
	}
}

func BenchmarkNodeAt(b *testing.B) {
	src := []byte(`
		local function fib(n)
			if n < 2 then return n end
			return fib(n-1) + fib(n-2)
		end
	`)

	tree := ast.NewTree(src)

	p := parser.New(src, tree, 0)
	p.Parse()

	b.ReportAllocs()

	for b.Loop() {
		// Search for 'n' in 'n < 2' (offset ~35)
		tree.NodeAt(35)
	}
}
