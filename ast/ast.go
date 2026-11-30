package ast

import (
	"bytes"
	"unicode/utf8"
	"unsafe"

	"github.com/FRFlo/lugo/token"
)

// NodeKind defines what type of syntax this node represents.
type NodeKind uint8

type Attr uint32

const (
	KindInvalid NodeKind = iota
	KindFile
	KindBlock
	KindLocalAssign // local a = 1
	KindAssign      // a = 1
	KindIdent
	KindNumber
	KindString
	KindHashedString
	KindBinaryExpr // a + b
	KindUnaryExpr  // -a
	KindParenExpr

	KindNil
	KindTrue
	KindFalse
	KindVararg
	KindFunctionExpr
	KindTableExpr

	KindIndexExpr  // a[b]
	KindMemberExpr // a.b
	KindCallExpr   // a(b)

	KindRecordField // a = 1 inside a table
	KindIndexField  // [a] = 1 inside a table
	KindMethodCall  // a:b()
	KindMethodName  // a:b in function definition <-- NEW

	KindExprList
	KindNameList

	KindBreak
	KindReturn
	KindLabel
	KindGoto
	KindDo
	KindWhile
	KindRepeat
	KindIf
	KindElseIf
	KindElse
	KindForNum
	KindForIn
	KindLocalFunction
	KindFunctionStmt
)

const (
	AttrNone Attr = iota
	AttrConst
	AttrClose
)

// NodeID is an index into the Tree's Nodes slice.
type NodeID uint32

// InvalidNode is used to represent an empty or missing child.
const InvalidNode NodeID = 0

// Node is a packed, uniform structure for all AST nodes.
type Node struct {
	Start, End uint32
	Parent     NodeID
	Left       NodeID
	Right      NodeID
	Extra      uint32   // Index into Tree.ExtraList
	Count      uint32   // Number of items in ExtraList
	Kind       NodeKind // 1 byte
	Flags      uint8
}

// Tree holds the source code and all AST data in flat arrays.
// Reusing this for multiple files results in zero allocs.
type Tree struct {
	Source []byte
	Root   NodeID

	// PositionEncoding is the LSP character encoding used by Position and
	// Offset. It defaults to UTF-16, the LSP fallback encoding.
	PositionEncoding string

	Nodes     []Node
	Comments  []token.Token // Store comment boundaries continuously
	ExtraList []NodeID      // A flattened list of child nodes for N-ary structures

	// LineOffsets stores the byte offset of the start of each line
	LineOffsets []uint32
}

func NewTree(source []byte) *Tree {
	sourceLen := len(source)

	// Keep reservations proportional to the input. The old fixed minimums made
	// even empty and tiny trees allocate several sizeable backing arrays (the
	// server creates an empty tree for its shared parser).
	capLines := sourceLen/30 + 1
	// Large parsed workspaces use about one node per 7 bytes, one extra child
	// per 18 bytes, and one comment per 500 bytes. Keep the node reservation
	// conservative for dense files and trim excess extra/comment capacity.
	capNodes := sourceLen/4 + 1
	capExtra := sourceLen/10 + 1
	capComments := sourceLen/75 + 1

	lines := make([]uint32, 1, capLines)

	lines[0] = 0
	lines = computeLineOffsets(source, lines)

	t := &Tree{
		Source:           source,
		Nodes:            make([]Node, 1, capNodes), // reserve index 0
		ExtraList:        make([]NodeID, 0, capExtra),
		Comments:         make([]token.Token, 0, capComments),
		LineOffsets:      lines,
		PositionEncoding: "utf-16",
	}

	t.Nodes[0] = Node{Kind: KindInvalid, Start: 0xFFFFFFFF, End: 0xFFFFFFFF}

	return t
}

// SetPositionEncoding selects one of the encodings defined by LSP 3.18.
// Unknown values intentionally fall back to UTF-16.
func (t *Tree) SetPositionEncoding(encoding string) {
	switch encoding {
	case "utf-8", "utf-16", "utf-32":
		t.PositionEncoding = encoding
	default:
		t.PositionEncoding = "utf-16"
	}
}

// Position converts a byte offset to a 0-indexed Line and Column
func (t *Tree) Position(offset uint32) (line, col uint32) {
	lines := t.LineOffsets
	low, high := 0, len(lines)

	for low < high {
		mid := int(uint(low+high) >> 1)

		if lines[mid] <= offset {
			low = mid + 1
		} else {
			high = mid
		}
	}

	lineIdx := uint32(low - 1)

	if uint(lineIdx) < uint(len(lines)) {
		safeOffset := min(offset, uint32(len(t.Source)))

		startOffset := min(lines[lineIdx], safeOffset)
		lineEnd := uint32(len(t.Source))
		if int(lineIdx)+1 < len(lines) {
			lineEnd = lines[lineIdx+1] - 1 // Exclude the LF line terminator.
			if lineEnd > lines[lineIdx] && t.Source[lineEnd-1] == '\r' {
				lineEnd-- // CR is part of the CRLF terminator too.
			}
		}
		safeOffset = min(safeOffset, lineEnd)

		colBytes := t.Source[startOffset:safeOffset]

		var hasNonASCII bool

		for i := range colBytes {
			if colBytes[i] >= utf8.RuneSelf {
				hasNonASCII = true
				break
			}
		}

		if t.PositionEncoding == "utf-8" || !hasNonASCII {
			return lineIdx, uint32(len(colBytes))
		}

		var col uint32

		for i := 0; i < len(colBytes); {
			if colBytes[i] < utf8.RuneSelf {
				col++

				i++

				continue
			}

			r, size := utf8.DecodeRune(colBytes[i:])
			if t.PositionEncoding == "utf-32" {
				col++
			} else if r > 0xFFFF {
				col += 2 // Surrogate pair
			} else {
				col += 1
			}

			i += size
		}

		return lineIdx, col
	}

	return 0, 0
}

// Offset converts a 0-indexed Line and Column into a byte offset
func (t *Tree) Offset(line, col uint32) uint32 {
	lines := t.LineOffsets

	if uint(line) < uint(len(lines)) {
		lineStart := lines[line]
		rem := t.Source[lineStart:]
		lineEnd := uint32(len(t.Source))
		if int(line)+1 < len(lines) {
			lineEnd = lines[line+1] - 1 // Exclude the LF line terminator.
			if lineEnd > lineStart && t.Source[lineEnd-1] == '\r' {
				lineEnd-- // CR is part of the CRLF terminator too.
			}
		}
		rem = rem[:lineEnd-lineStart]

		var (
			currentCol uint32
			i          int
		)

		for i < len(rem) && currentCol < col {
			if rem[i] < utf8.RuneSelf {
				currentCol++
				i++
				continue
			}

			r, size := utf8.DecodeRune(rem[i:])
			switch t.PositionEncoding {
			case "utf-8":
				currentCol += uint32(size)
			case "utf-32":
				currentCol++
			case "utf-16":
				if r > 0xFFFF {
					currentCol += 2
				} else {
					currentCol++
				}
			default:
				currentCol++
			}

			i += size
		}

		offset := lineStart + uint32(i)

		if offset > uint32(len(t.Source)) {
			return uint32(len(t.Source))
		}

		return offset
	}

	return uint32(len(t.Source))
}

// NodeAt finds the narrowest AST node containing the given byte offset in O(log depth) time.
func (t *Tree) NodeAt(offset uint32) NodeID {
	curr := t.Root

	if int(curr) >= len(t.Nodes) {
		return InvalidNode
	}

	if curr == InvalidNode || offset < t.Nodes[curr].Start || offset > t.Nodes[curr].End {
		return InvalidNode
	}

	for {
		if int(curr) >= len(t.Nodes) {
			return InvalidNode
		}

		node := t.Nodes[curr]

		var next = InvalidNode

		check := func(childID NodeID) {
			if childID != InvalidNode && next == InvalidNode {
				c := t.Nodes[childID]
				if offset >= c.Start && offset <= c.End {
					next = childID
				}
			}
		}

		check(node.Left)
		check(node.Right)

		if node.Kind == KindForIn {
			check(NodeID(node.Extra))
		}

		if next == InvalidNode && node.Count > 0 {
			if node.Kind == KindBlock || node.Kind == KindFile {
				// Binary search, yay!
				low, high := 0, int(node.Count)

				for low < high {
					mid := int(uint(low+high) >> 1)

					childID := t.ExtraList[node.Extra+uint32(mid)]

					c := t.Nodes[childID]

					if offset < c.Start {
						high = mid
					} else if offset > c.End {
						low = mid + 1
					} else {
						next = childID

						break
					}
				}
			} else {
				// Linear scan for unordered or small extra lists
				for i := range node.Count {
					check(t.ExtraList[node.Extra+uint32(i)])
				}
			}
		}

		if next != InvalidNode {
			curr = next
		} else {
			return curr
		}
	}
}

// IndexOfExtra finds the index of targetID within the ExtraList of listNodeID.
func (t *Tree) IndexOfExtra(listNodeID, targetID NodeID) int {
	if listNodeID == InvalidNode || int(listNodeID) >= len(t.Nodes) {
		return -1
	}

	node := t.Nodes[listNodeID]

	for i := range node.Count {
		if t.ExtraList[node.Extra+uint32(i)] == targetID {
			return int(i)
		}
	}

	return -1
}

// AddNode pushes a node to the flat array and returns its ID.
func (t *Tree) AddNode(n Node) NodeID {
	id := NodeID(len(t.Nodes))

	n.Parent = InvalidNode

	t.Nodes = append(t.Nodes, n)

	if n.Left != InvalidNode {
		t.Nodes[n.Left].Parent = id
	}

	if n.Right != InvalidNode {
		t.Nodes[n.Right].Parent = id
	}

	if n.Kind == KindForIn && NodeID(n.Extra) != InvalidNode {
		t.Nodes[n.Extra].Parent = id
	}

	for i := uint32(0); i < n.Count; i++ {
		child := t.ExtraList[n.Extra+uint32(i)]

		if child != InvalidNode {
			t.Nodes[child].Parent = id
		}
	}

	return id
}

// TrimOversized releases AST backing arrays that grew beyond normal files.
// Existing nodes and offsets are preserved; only excess capacity is dropped.
func (t *Tree) TrimOversized(maxCap int) {
	if t == nil {
		return
	}
	if cap(t.Nodes) > maxCap {
		nodes := make([]Node, len(t.Nodes))
		copy(nodes, t.Nodes)
		t.Nodes = nodes
	}
	if cap(t.ExtraList) > maxCap {
		extra := make([]NodeID, len(t.ExtraList))
		copy(extra, t.ExtraList)
		t.ExtraList = extra
	}
	if cap(t.Comments) > maxCap {
		comments := make([]token.Token, len(t.Comments))
		copy(comments, t.Comments)
		t.Comments = comments
	}
	if cap(t.LineOffsets) > maxCap {
		lines := make([]uint32, len(t.LineOffsets))
		copy(lines, t.LineOffsets)
		t.LineOffsets = lines
	}
}

func (t *Tree) Reset(source []byte) {
	t.Source = source

	if cap(t.Nodes) < len(source)/10 {
		t.Nodes = make([]Node, 1, len(source)/10+1024)
		t.ExtraList = make([]NodeID, 0, len(source)/20+512)
		t.Nodes[0] = Node{Kind: KindInvalid, Start: 0xFFFFFFFF, End: 0xFFFFFFFF}
	} else if len(t.Nodes) > 0 {
		t.Nodes = t.Nodes[:1]
		t.ExtraList = t.ExtraList[:0]
	}

	t.Comments = t.Comments[:0]

	if len(t.LineOffsets) > 0 {
		t.LineOffsets = t.LineOffsets[:1]
	}

	t.LineOffsets = computeLineOffsets(source, t.LineOffsets)
}

func computeLineOffsets(source []byte, lines []uint32) []uint32 {
	var offset int

	for offset < len(source) {
		idx := bytes.IndexByte(source[offset:], '\n')
		if idx == -1 {
			break
		}

		offset += idx + 1

		lines = append(lines, uint32(offset))
	}

	return lines
}

// HashBytes implements the FNV-1a 64-bit hash algorithm for zero-alloc map keys
func HashBytes(b []byte) uint64 {
	var hash uint64 = 14695981039346656037

	if len(b) > 0 {
		_ = b[len(b)-1] // BCE

		for i := range b {
			hash ^= uint64(b[i])
			hash *= 1099511628211
		}
	}

	return hash
}

// HashBytesConcat computes the FNV-1a hash of multiple byte slices separated by a dot,
// without allocating a new concatenated slice on the heap.
func HashBytesConcat(a, sep, b []byte) uint64 {
	var hash uint64 = 14695981039346656037

	if len(a) > 0 {
		_ = a[len(a)-1] // BCE

		for i := range a {
			hash ^= uint64(a[i])
			hash *= 1099511628211
		}
	}

	if len(sep) > 0 {
		_ = sep[len(sep)-1] // BCE

		for i := range sep {
			hash ^= uint64(sep[i])
			hash *= 1099511628211
		}
	}

	if len(b) > 0 {
		_ = b[len(b)-1] // BCE

		for i := range b {
			hash ^= uint64(b[i])
			hash *= 1099511628211
		}
	}

	return hash
}

// String safely converts a byte slice to a string with zero allocations.
// WARNING: Do not use this for strings that will be permanently cached
// (e.g. GlobalSymbol.Name) as it keeps the underlying byte slice in memory.
func String(b []byte) string {
	if len(b) == 0 {
		return ""
	}

	return unsafe.String(unsafe.SliceData(b), len(b))
}
