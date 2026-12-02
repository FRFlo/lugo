package lsp

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/FRFlo/lugo/ast"
)

// fiveMGTAUnitIntervalLiteral accepts only numeric literals, optionally negated or parenthesized.
func fiveMGTAUnitIntervalLiteral(doc *Document, id ast.NodeID) (float64, bool) {
	negative := false
	for id != ast.InvalidNode && int(id) < len(doc.Tree.Nodes) {
		n := doc.Tree.Nodes[id]
		if n.Start > n.End || n.End > uint32(len(doc.Source())) {
			return 0, false
		}
		switch n.Kind {
		case ast.KindParenExpr:
			id = n.Left
		case ast.KindUnaryExpr:
			if n.Start >= uint32(len(doc.Source())) || doc.Source()[n.Start] != '-' {
				return 0, false
			}
			negative = !negative
			id = n.Right
		case ast.KindNumber:
			raw := string(doc.Source()[n.Start:n.End])
			if strings.HasPrefix(strings.ToLower(raw), "0x") && !strings.ContainsAny(raw, "pP") {
				raw += "p0"
			}
			value, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(value) {
				return 0, false
			}
			if negative {
				value = -value
			}
			return value, true
		default:
			return 0, false
		}
	}
	return 0, false
}

func (s *Server) buildFiveMGTAAnimationNumericDiagnostics(doc *Document) []Diagnostic {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return nil
	}
	var diagnostics []Diagnostic
	for id := ast.NodeID(1); int(id) < len(doc.Tree.Nodes); id++ {
		call := doc.Tree.Nodes[id]
		if call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) {
			continue
		}
		fn := doc.Tree.Nodes[call.Left]
		if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) || doc.referenceAt(call.Left) != ast.InvalidNode {
			continue
		}
		var argument uint32
		var parameter string
		switch string(doc.Source()[fn.Start:fn.End]) {
		case "TaskPlayAnim":
			argument, parameter = 7, "playbackRate"
		case "TaskPlayAnimAdvanced":
			argument, parameter = 13, "animTime"
		default:
			continue
		}
		arg := callArgument(doc, call, argument)
		value, ok := fiveMGTAUnitIntervalLiteral(doc, arg)
		if !ok || (value >= 0 && value <= 1) {
			continue
		}
		ctx := s.resolveSymbolNode(doc.URI, doc, call.Left)
		if ctx == nil {
			continue
		}
		native := false
		for _, def := range ctx.GlobalDefs {
			if _, ok := fiveMNativeMetadataFor(s.Documents[def.URI], def.NodeID); !ok {
				native = false
				break
			}
			native = true
		}
		if len(ctx.GlobalDefs) == 0 {
			_, native = fiveMNativeMetadataFor(ctx.TargetDoc, ctx.TargetDefID)
		}
		if !native {
			continue
		}
		diagnostics = append(diagnostics, Diagnostic{
			Range: getNodeRange(doc.Tree, arg), Severity: SeverityWarning,
			Code:    "fivem-animation-parameter-range",
			Message: fmt.Sprintf("%s must be between 0.0 and 1.0.", parameter),
		})
	}
	return diagnostics
}
