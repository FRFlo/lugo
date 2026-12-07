package lsp

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/FRFlo/lugo/ast"
	"github.com/FRFlo/lugo/localization"
)

type SemanticToken struct {
	Start     uint32
	End       uint32
	TokenType uint32
	Modifiers uint32
}

func markupContent(markdown string, markdownSupport bool) MarkupContent {
	if markdownSupport {
		return MarkupContent{Kind: "markdown", Value: markdown}
	}
	plain := strings.NewReplacer("```lua\n", "", "```\n", "", "```", "", "**", "", "__", "", "`", "").Replace(markdown)
	return MarkupContent{Kind: "plaintext", Value: plain}
}

func (s *Server) hoverContent(markdown string) MarkupContent {
	return markupContent(markdown, s.hoverMarkdownSupport)
}

func (s *Server) completionContent(markdown string) MarkupContent {
	return markupContent(markdown, s.completionMarkdownSupport)
}

func ctxDisplayNameForSignature(doc *Document, nodeID ast.NodeID) string {
	if doc == nil || nodeID == ast.InvalidNode || int(nodeID) >= len(doc.Tree.Nodes) {
		return ""
	}

	node := doc.Tree.Nodes[nodeID]
	if node.Start <= node.End && node.End <= uint32(len(doc.Source())) {
		return ast.String(doc.Source()[node.Start:node.End])
	}

	return ""
}

func fiveMEventCompletionCall(doc *Document, offset uint32) (string, bool) {
	if doc == nil || doc.Tree == nil {
		return "", false
	}

	currID := doc.Tree.NodeAt(offset)
	if currID == ast.InvalidNode || int(currID) >= len(doc.Tree.Nodes) {
		return "", false
	}

	currNode := doc.Tree.Nodes[currID]
	if currNode.Kind != ast.KindString || offset < currNode.Start || offset > currNode.End {
		return "", false
	}

	callID := currNode.Parent
	if callID == ast.InvalidNode || int(callID) >= len(doc.Tree.Nodes) {
		return "", false
	}

	callNode := doc.Tree.Nodes[callID]
	if callNode.Kind != ast.KindCallExpr || callNode.Count == 0 || callNode.Extra >= uint32(len(doc.Tree.ExtraList)) {
		return "", false
	}

	if doc.Tree.ExtraList[callNode.Extra] != currID {
		return "", false
	}

	if callNode.Left == ast.InvalidNode || int(callNode.Left) >= len(doc.Tree.Nodes) {
		return "", false
	}

	leftNode := doc.Tree.Nodes[callNode.Left]
	if leftNode.Kind != ast.KindIdent || leftNode.Start > leftNode.End || leftNode.End > uint32(len(doc.Source())) {
		return "", false
	}

	callName := ast.String(doc.Source()[leftNode.Start:leftNode.End])
	switch callName {
	case "TriggerLatentServerEvent":
		return "TriggerServerEvent", true
	case "TriggerLatentClientEvent":
		return "TriggerClientEvent", true
	case "AddEventHandler", "TriggerEvent", "TriggerServerEvent", "TriggerClientEvent":
		return callName, true
	default:
		return "", false
	}
}

func (s *Server) getFiveMEventReferenceLocations(doc *Document, offset uint32) []Location {
	if s == nil || doc == nil || doc.Tree == nil {
		return nil
	}

	sourceEvent, ok := doc.fiveMEventAtOffset(offset)
	if !ok || sourceEvent.Name == "" {
		return nil
	}

	type eventReferenceKey struct {
		URI    string
		NodeID ast.NodeID
	}

	var locations []Location
	seen := make(map[eventReferenceKey]struct{})

	for targetURI, targetDoc := range s.Documents {
		if targetDoc == nil || targetDoc.Tree == nil {
			continue
		}

		for _, target := range targetDoc.FiveMEvents {
			if target.Name != sourceEvent.Name || target.NodeID == ast.InvalidNode {
				continue
			}

			key := eventReferenceKey{URI: targetURI, NodeID: target.NodeID}
			if _, ok := seen[key]; ok {
				continue
			}

			seen[key] = struct{}{}
			locations = append(locations, Location{
				URI:   targetURI,
				Range: targetDoc.fiveMEventNameRange(target.NodeID),
			})
		}
	}

	slices.SortFunc(locations, func(a, b Location) int {
		return cmp.Or(
			cmp.Compare(a.URI, b.URI),
			cmp.Compare(a.Range.Start.Line, b.Range.Start.Line),
			cmp.Compare(a.Range.Start.Character, b.Range.Start.Character),
		)
	})

	return locations
}

func (s *Server) lookupFiveMExportDefs(doc *Document, exportRes, funcName string) []GlobalSymbol {
	if s == nil || doc == nil || exportRes == "" || funcName == "" {
		return nil
	}

	resObj := s.resolveFiveMResource(exportRes)
	if resObj == nil {
		return nil
	}

	defs, isExported := s.getFiveMResourceExportDefinitions(resObj, funcName)
	if !isExported {
		return nil
	}

	return defs
}

func (s *Server) handleHover(req Request) {
	var params struct {
		TextDocumentPositionParams
		LugoTableDepth *int `json:"lugoTableDepth,omitempty"`
	}

	err := json.Unmarshal(req.Params, &params)
	if err != nil {
		return
	}

	uri := s.normalizeURI(params.TextDocument.URI)
	doc, ok := s.Documents[uri]
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	offset := doc.Tree.Offset(params.Position.Line, params.Position.Character)
	if hover := s.gtaIPLandRadioHover(doc, offset); hover != nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: hover})
		return
	}
	if hover := s.gtaModelHover(doc, offset); hover != nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: hover})
		return
	}
	if hover := s.gtaVehicleModTypeHover(doc, offset); hover != nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: hover})
		return
	}
	if hover := s.gtaInteriorHover(doc, offset); hover != nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: hover})
		return
	}
	if hover := s.gtaHairColorHover(doc, offset); hover != nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: hover})
		return
	}
	if hover := s.gtaEventTypeHover(doc, offset); hover != nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: hover})
		return
	}
	if hover := s.gtaVehicleColorHover(doc, offset); hover != nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: hover})
		return
	}
	if hover := s.gtaExplosionHover(doc, offset); hover != nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: hover})
		return
	}
	if text, r, ok := s.gtaZoneHover(doc, offset); ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: Hover{Contents: s.hoverContent(text), Range: r}})
		return
	}
	if hover := s.gtaDrivingStyleHover(doc, offset); hover != nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: hover})
		return
	}
	if id := doc.Tree.NodeAt(offset); id != ast.InvalidNode && int(id) < len(doc.Tree.Nodes) {
		node := doc.Tree.Nodes[id]
		callID := node.Parent
		if trigger, ok := fiveMTriggerForCall(doc, callID); ok && (doc.Tree.Nodes[callID].Left == id || trigger.NodeID == id) {
			name := ctxDisplayNameForSignature(doc, doc.Tree.Nodes[callID].Left)
			if signatures := s.fiveMTriggerSignatures(doc, callID, trigger, name); len(signatures) > 0 {
				var labels []string
				for _, sig := range signatures {
					labels = append(labels, sig.Label)
				}
				hoverText := "```lua\n" + strings.Join(labels, "\n") + "\n```\n\n" + s.message("event.label") + "`" + trigger.Name + "`"
				if builtin, ok := lookupFiveMBuiltinEvent(trigger.Name); ok {
					hoverText += "\n\n" + builtinEventDocumentation(builtin, s.locale)
				}
				WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: Hover{Contents: s.hoverContent(hoverText)}})
				return
			}
		}
	}
	// FiveM event hover: if cursor is on a first-argument event name string in AddEventHandler/RegisterNetEvent/TriggerEvent/TriggerServerEvent/TriggerClientEvent
	if doc != nil {
		if currID := doc.Tree.NodeAt(offset); currID != ast.InvalidNode {
			currNode := doc.Tree.Nodes[currID]
			if currNode.Kind == ast.KindString || currNode.Kind == ast.KindIdent {
				parID := currNode.Parent
				if parID != ast.InvalidNode {
					if parNode := doc.Tree.Nodes[parID]; parNode.Kind == ast.KindCallExpr || parNode.Kind == ast.KindMethodCall {
						if int(parNode.Extra) < len(doc.Tree.ExtraList) {
							arg1ID := doc.Tree.ExtraList[parNode.Extra]
							if arg1ID == currID {
								if int(parNode.Left) < len(doc.Tree.Nodes) {
									leftNode := doc.Tree.Nodes[parNode.Left]
									if leftNode.Kind == ast.KindIdent {
										fname := string(doc.Source()[leftNode.Start:leftNode.End])
										switch fname {
										case "AddEventHandler", "RegisterNetEvent", "TriggerEvent", "TriggerServerEvent", "TriggerClientEvent":
											eventName := string(doc.Source()[currNode.Start:currNode.End])
											canonicalName := normalizeFiveMEventName(eventName)
											kindLabel := ""
											switch fname {
											case "AddEventHandler":
												kindLabel = s.message("event.kind.handler")
											case "RegisterNetEvent":
												kindLabel = s.message("event.kind.network-event")
											case "TriggerEvent":
												kindLabel = s.message("event.kind.local-trigger")
											case "TriggerServerEvent":
												kindLabel = s.message("event.kind.server-trigger")
											case "TriggerClientEvent":
												kindLabel = s.message("event.kind.client-trigger")
											}
											hoverText := "```lua\n" + canonicalName + " — " + kindLabel + "\n```"
											if be, ok := lookupFiveMBuiltinEvent(canonicalName); ok {
												hoverText += "\n\n" + builtinEventDocumentation(be, s.locale)
											}
											WriteMessage(s.Writer, Response{
												RPC: "2.0",
												ID:  req.ID,
												Result: Hover{
													Contents: s.hoverContent(hoverText),
												},
											})
											return
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
	ctx := s.resolveSymbolAt(uri, offset)

	var (
		hoverText string
		fromFile  string
		callable  string
		r         *Range
		identType TypeSet
	)

	depth := 1
	if params.LugoTableDepth != nil {
		depth = max(-1, *params.LugoTableDepth)
	}
	if ctx != nil && !ctx.IsProp {
		identType = s.hoverIdentifierType(doc, ctx)
	}
	detail, more := s.hoverTableDetail(doc, ctx, offset, depth, identType)
	displayType := func(summary string) string {
		if detail != "" {
			return detail
		}
		return summary
	}

	if ctx != nil {
		r = new(getNodeRange(doc.Tree, ctx.IdentNodeID))

		if ctx.TargetURI != "" && ctx.TargetURI != uri {
			fromFile = filepath.Base(ctx.TargetDoc.Path)
		}

		if ctx.TargetDoc != nil && ctx.TargetDefID != ast.InvalidNode {
			luadoc := *ctx.TargetDoc.GetLuaDoc(ctx.TargetDefID)
			targetIsImplicitSelf := ctx.IdentName == "self" && int(ctx.TargetDefID) < len(ctx.TargetDoc.Tree.Nodes) && ctx.TargetDoc.Tree.Nodes[ctx.TargetDefID].Kind == ast.KindMethodName
			if targetIsImplicitSelf {
				luadoc = LuaDoc{}
			}

			valID := ast.InvalidNode
			if !targetIsImplicitSelf {
				valID = ctx.TargetDoc.getAssignedValue(ctx.TargetDefID)
			}
			isFunc := valID != ast.InvalidNode && ctx.TargetDoc.Tree.Nodes[valID].Kind == ast.KindFunctionExpr

			var valStr string

			if valID != ast.InvalidNode && int(valID) < len(ctx.TargetDoc.Tree.Nodes) {
				vNode := ctx.TargetDoc.Tree.Nodes[valID]

				switch vNode.Kind {
				case ast.KindNumber, ast.KindString, ast.KindTrue, ast.KindFalse, ast.KindNil:
					if vNode.Start <= vNode.End && vNode.End <= uint32(len(ctx.TargetDoc.Source())) {
						valStr = " = " + ast.String(ctx.TargetDoc.Source()[vNode.Start:vNode.End])
					}
				}
			}

			var returnStr string

			if len(luadoc.Returns) == 1 {
				returnStr = ": " + luadoc.Returns[0].Type
			} else if len(luadoc.Returns) > 1 {
				var rTypes []string

				for _, r := range luadoc.Returns {
					rTypes = append(rTypes, r.Type)
				}

				returnStr = ": (" + strings.Join(rTypes, ", ") + ")"
			}

			var (
				code         string
				matchedField *LuaDocField
			)

			if isFunc {
				paramsStr := ctx.TargetDoc.getFunctionParams(valID, &luadoc)

				genericStr := ""
				if len(luadoc.Generics) > 0 {
					var gNames []string
					for _, g := range luadoc.Generics {
						gNames = append(gNames, g.Name)
					}
					genericStr = "<" + strings.Join(gNames, ", ") + ">"
				}

				signature := "(" + paramsStr + ")" + returnStr
				if expanded, ok := strings.CutPrefix(detail, "fun("); ok {
					signature = "(" + expanded
				}
				code = "function " + ctx.DisplayName + genericStr + signature
				if !ctx.IsGlobal && !ctx.IsProp && ctx.TargetDefID == ctx.IdentNodeID {
					code = "local " + code
				}
			} else {
				if ctx.IsProp && (ctx.TargetURI != uri || ctx.TargetDefID != ctx.IdentNodeID) {
					for i := range luadoc.Fields {
						if luadoc.Fields[i].Name == ctx.IdentName {
							matchedField = &luadoc.Fields[i]
							break
						}
					}
				}

				if matchedField != nil {
					fieldType := matchedField.Type
					parentID := doc.Tree.Nodes[ctx.IdentNodeID].Parent
					if parentID != ast.InvalidNode && int(parentID) < len(doc.Tree.Nodes) {
						parent := doc.Tree.Nodes[parentID]
						if parent.Kind == ast.KindMemberExpr || parent.Kind == ast.KindIndexExpr {
							inferred := doc.InferType(parentID)
							if inferred.Basics != TypeUnknown || inferred.CustomName != "" {
								fieldType = inferred.Format()
							}
						}
					}
					code = ctx.DisplayName + ": " + displayType(fieldType) + valStr

					luadoc.Description = matchedField.Desc
					luadoc.Params = nil
					luadoc.Returns = nil
				} else if luadoc.Class != nil {
					code = "class " + luadoc.Class.Name

					parents := luadoc.Class.Parents
					if len(parents) == 0 && luadoc.Class.Parent != "" {
						parents = []string{luadoc.Class.Parent}
					}
					if len(parents) > 0 {
						code += " : " + strings.Join(parents, ", ")
					}

					if strings.HasPrefix(detail, "{") {
						code += " " + detail
					}

					if luadoc.Class.Desc != "" {
						if luadoc.Description != "" {
							luadoc.Description = luadoc.Class.Desc + "\n\n" + luadoc.Description
						} else {
							luadoc.Description = luadoc.Class.Desc
						}
					}
				} else if luadoc.Alias != nil {
					code = "alias " + luadoc.Alias.Name + " = " + displayType(luadoc.Alias.Type)

					if luadoc.Alias.Desc != "" {
						if luadoc.Description != "" {
							luadoc.Description = luadoc.Alias.Desc + "\n\n" + luadoc.Description
						} else {
							luadoc.Description = luadoc.Alias.Desc
						}
					}
				} else if luadoc.Type != nil {
					code = ctx.DisplayName + ": " + displayType(luadoc.Type.Type) + valStr

					if luadoc.Type.Desc != "" {
						if luadoc.Description != "" {
							luadoc.Description = luadoc.Type.Desc + "\n\n" + luadoc.Description
						} else {
							luadoc.Description = luadoc.Type.Desc
						}
					}
				} else {
					baseType := identType
					if ctx.IsProp {
						baseType = ctx.TargetDoc.InferType(ctx.TargetDefID)
					}

					if ctx.IsProp {
						inferred := doc.ContextualType(ctx.IdentNodeID, offset, baseType)
						if inferred.IsCallable() {
							callable = buildCallableHoverText(ctx.DisplayName, inferred, s.locale)
						}

						typeStr := displayType(inferred.Format())
						if typeStr != "any" {
							code = ctx.DisplayName + ": " + typeStr + valStr
						} else {
							code = ctx.DisplayName + valStr
						}
					} else if ctx.TargetURI == uri && ctx.TargetDefID == doc.referenceAt(ctx.IdentNodeID) {
						var attrStr string

						if ast.Attr(ctx.TargetDoc.Tree.Nodes[ctx.TargetDefID].Extra) == ast.AttrConst {
							attrStr = " <const>"
						} else if ast.Attr(ctx.TargetDoc.Tree.Nodes[ctx.TargetDefID].Extra) == ast.AttrClose {
							attrStr = " <close>"
						}

						inferred := doc.ContextualType(ctx.IdentNodeID, offset, baseType)
						if inferred.IsCallable() {
							callable = buildCallableHoverText(ctx.DisplayName, inferred, s.locale)
						}

						typeStr := displayType(inferred.Format())
						if typeStr != "any" {
							code = "local " + ctx.DisplayName + attrStr + ": " + typeStr + valStr
						} else {
							code = "local " + ctx.DisplayName + attrStr + valStr
						}
					} else {
						inferred := doc.ContextualType(ctx.IdentNodeID, offset, baseType)
						if inferred.IsCallable() {
							callable = buildCallableHoverText(ctx.DisplayName, inferred, s.locale)
						}

						typeStr := displayType(inferred.Format())
						if typeStr != "any" {
							code = "global " + ctx.DisplayName + ": " + typeStr + valStr
						} else {
							code = "global " + ctx.DisplayName + valStr
						}
					}
				}
			}

			var docBuilder strings.Builder

			nativeMeta, isNative := fiveMNativeMetadataFor(ctx.TargetDoc, ctx.TargetDefID)
			if isNative {
				docBuilder.WriteString(fmt.Sprintf(s.message("hover.native-header"), nativeMeta.Namespace, nativeMeta.Context) + "\n\n")
			}

			if luadoc.IsDeprecated {
				docBuilder.WriteString("**@deprecated**")

				if luadoc.DeprecatedMsg != "" {
					docBuilder.WriteString(" - " + luadoc.DeprecatedMsg)
				}

				docBuilder.WriteString("\n\n")
			}

			if luadoc.Description != "" {
				if isNative {
					nativeDoc := fiveMNativeDocumentation(nativeMeta, s.locale)
					nativeHeader := fmt.Sprintf(s.message("hover.native-header"), nativeMeta.Namespace, nativeMeta.Context)
					docBuilder.WriteString(strings.TrimPrefix(nativeDoc, nativeHeader) + "\n\n")
				} else {
					docBuilder.WriteString(s.stdlibDocumentation(ctx.TargetDoc, luadoc.Description) + "\n\n")
				}
			}

			if len(luadoc.Generics) > 0 {
				docBuilder.WriteString(s.message("hover.generics"))

				for _, g := range luadoc.Generics {
					docBuilder.WriteString("* **`" + g.Name + "`**")

					if g.Parent != "" {
						docBuilder.WriteString(" : *`" + g.Parent + "`*")
					}

					docBuilder.WriteString("\n")
				}

				docBuilder.WriteString("\n")
			}

			if len(luadoc.Params) > 0 {
				docBuilder.WriteString(s.message("hover.parameters"))

				for _, p := range luadoc.Params {
					docBuilder.WriteString("* **`" + p.Name + "`**")

					if p.Type != "" {
						docBuilder.WriteString(" *`" + p.Type + "`*")
					}

					if p.Desc != "" {
						// Replace newlines with indented newlines for list alignment
						desc := strings.ReplaceAll(p.Desc, "\n", "\n  ")
						docBuilder.WriteString(" - " + desc)
					}

					docBuilder.WriteString("\n")
				}

				docBuilder.WriteString("\n")
			}

			if len(luadoc.Returns) > 0 {
				docBuilder.WriteString(s.message("hover.returns"))

				for _, ret := range luadoc.Returns {
					docBuilder.WriteString("* ")

					if ret.Type != "" {
						docBuilder.WriteString("*`" + ret.Type + "`*")
					}

					if ret.Desc != "" {
						if ret.Type != "" {
							docBuilder.WriteString(" - ")
						}

						desc := strings.ReplaceAll(ret.Desc, "\n", "\n  ")
						docBuilder.WriteString(desc)
					}

					docBuilder.WriteString("\n")
				}

				docBuilder.WriteString("\n")
			}

			if len(luadoc.Fields) > 0 && matchedField == nil {
				docBuilder.WriteString(s.message("hover.fields"))

				for _, f := range luadoc.Fields {
					docBuilder.WriteString("* **`" + f.Name + "`**")

					if f.Type != "" {
						docBuilder.WriteString(" *`" + f.Type + "`*")
					}

					if f.Desc != "" {
						desc := strings.ReplaceAll(f.Desc, "\n", "\n  ")
						docBuilder.WriteString(" - " + desc)
					}

					docBuilder.WriteString("\n")
				}

				docBuilder.WriteString("\n")
			}

			if len(luadoc.Overloads) > 0 {
				docBuilder.WriteString(s.message("hover.overloads"))

				for _, o := range luadoc.Overloads {
					docBuilder.WriteString("```lua\n" + o + "\n```\n")
				}

				docBuilder.WriteString("\n")
			}

			if len(luadoc.See) > 0 {
				docBuilder.WriteString(s.message("hover.see-also"))

				for _, see := range luadoc.See {
					docBuilder.WriteString("* `" + see + "`\n")
				}

				docBuilder.WriteString("\n")
			}

			docString := strings.TrimSpace(docBuilder.String())

			hoverText = "```lua\n" + code + "\n```"

			if docString != "" {
				hoverText += "\n\n---\n\n" + docString
			}

			if callable != "" {
				hoverText += "\n\n---\n\n" + callable
			}

			if fromFile != "" {
				if after, ok := strings.CutPrefix(ctx.TargetURI, embeddedStdlibURIPrefix); ok {
					hoverText += fmt.Sprintf(s.message("hover.standard-library"), after)
				} else {
					hoverText += fmt.Sprintf(s.message("hover.defined-in"), fromFile)
				}
			}
		} else {
			baseType := identType

			if ctx.IsProp {
				pID := doc.Tree.Nodes[ctx.IdentNodeID].Parent
				if pID != ast.InvalidNode {
					pNode := doc.Tree.Nodes[pID]

					switch pNode.Kind {
					case ast.KindMemberExpr:
						baseType = doc.InferType(pID)
					case ast.KindMethodCall, ast.KindMethodName:
						baseType = doc.InferType(pID)
					}
				}
			}

			inferred := doc.ContextualType(ctx.IdentNodeID, offset, baseType)
			if inferred.IsCallable() {
				callable = buildCallableHoverText(ctx.DisplayName, inferred, s.locale)
			}
			typeStr := displayType(inferred.Format())

			if ctx.IsProp {
				if typeStr != "any" {
					hoverText = "```lua\n" + ctx.DisplayName + ": " + typeStr + "\n```"
				} else {
					hoverText = "```lua\n" + ctx.DisplayName + s.message("hover.field") + "\n```"
				}
			} else {
				if typeStr != "any" {
					hoverText = "```lua\nglobal " + ctx.DisplayName + ": " + typeStr + "\n```"
				} else {
					hoverText = "```lua\nglobal " + ctx.DisplayName + "\n```"
				}
			}

			if callable != "" {
				hoverText += "\n\n---\n\n" + callable
			}
		}
	}

	if s.FeatureHoverEval {
		if startOff, endOff, evalVal, ok := doc.FindEvaluableParent(offset); ok {
			evalStr := fmt.Sprintf(s.message("hover.evaluates"), evalVal)

			if hoverText != "" {
				hoverText += evalStr
			} else {
				hoverText = strings.TrimPrefix(evalStr, "\n\n---\n\n")
			}

			r = new(getRange(doc.Tree, startOff, endOff))
		}
	}

	if hoverText == "" {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	var tableInfo *HoverTableInfo
	if detail != "" || more {
		tableInfo = &HoverTableInfo{Depth: depth, More: more}
	}

	WriteMessage(s.Writer, Response{
		RPC: "2.0",
		ID:  req.ID,
		Result: Hover{
			Contents:  s.hoverContent(hoverText),
			Range:     r,
			LugoTable: tableInfo,
		},
	})
}

func (s *Server) handleCompletion(req Request) {
	var params CompletionParams

	err := json.Unmarshal(req.Params, &params)
	if err != nil {
		return
	}

	uri := s.normalizeURI(params.TextDocument.URI)

	doc, ok := s.Documents[uri]
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}
	completionData := map[string]any{"uri": uri}

	offset := doc.Tree.Offset(params.Position.Line, params.Position.Character)

	items := make([]CompletionItem, 0, 64)
	seen := make(map[string]int)

	addCompletion := func(label string, kind CompletionItemKind, detail string, isDep bool, sortText string, insertText string, insertFormat InsertTextFormat) (int, bool) {
		if label == "" {
			return 0, false
		}
		if index, ok := seen[label]; ok {
			return index - 1, false
		}

		seen[label] = len(items) + 1

		var tags []CompletionItemTag

		if isDep {
			tags = append(tags, CompletionItemTagDeprecated)
		}

		items = append(items, CompletionItem{
			Label:            label,
			Kind:             kind,
			Detail:           detail,
			SortText:         sortText,
			Tags:             tags,
			InsertText:       insertText,
			InsertTextFormat: insertFormat,
		})

		return len(items) - 1, true
	}

	if mods, ok := s.gtaVehicleModTypeCompletion(doc, offset); ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: mods})
		return
	}

	if colors, ok := s.gtaHairColorCompletion(doc, offset); ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: colors})
		return
	}

	if events, ok := s.gtaEventTypeCompletion(doc, offset); ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: events})
		return
	}

	if colors, ok := s.gtaVehicleColorCompletion(doc, offset); ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: colors})
		return
	}

	if explosions, ok := s.gtaExplosionCompletion(doc, offset); ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: explosions})
		return
	}

	if decorations, ok := s.gtaDecorationCompletion(doc, offset); ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: decorations})
		return
	}

	if pickups, ok := s.gtaPickupCompletion(doc, offset); ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: pickups})
		return
	}

	if models, ok := s.gtaModelCompletion(doc, offset); ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: models})
		return
	}

	if effects, ok := s.gtaParticleEffectCompletion(doc, offset); ok {
		gtaCompletionEdits(doc, offset, effects.Items)
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: effects})
		return
	}

	if particles, ok := s.gtaParticleCompletion(doc, offset); ok {
		gtaCompletionEdits(doc, offset, particles.Items)
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: particles})
		return
	}

	if interiors, ok := s.gtaInteriorCompletion(doc, offset); ok {
		gtaCompletionEdits(doc, offset, interiors.Items)
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: interiors})
		return
	}

	if speeches, ok := s.gtaSpeechCompletion(doc, offset); ok {
		gtaCompletionEdits(doc, offset, speeches.Items)
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: speeches})
		return
	}

	if sounds, ok := s.gtaAudioCompletion(doc, offset); ok {
		gtaCompletionEdits(doc, offset, sounds.Items)
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: sounds})
		return
	}

	if animations, ok := s.gtaAnimationCompletion(doc, offset); ok {
		gtaCompletionEdits(doc, offset, animations.Items)
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: animations})
		return
	}

	if gtaItems, incomplete := s.gtaNativeCompletions(doc, offset); gtaItems != nil {
		gtaCompletionEdits(doc, offset, gtaItems)
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: CompletionList{Items: gtaItems, IsIncomplete: incomplete}})
		return
	}

	if doc.IsFiveMManifest {
		for _, item := range s.manifestPathCompletions(doc, offset) {
			items = append(items, item)
		}
		if len(items) > 0 {
			WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: CompletionList{Items: items}})
			return
		}
	}

	if callName, ok := fiveMEventCompletionCall(doc, offset); ok {
		addFiveMEventCompletions := func() {
			var callID ast.NodeID
			var trigger FiveMEventInfo
			var hasTrigger bool
			if id := doc.Tree.NodeAt(offset); id != ast.InvalidNode && int(id) < len(doc.Tree.Nodes) {
				callID = doc.Tree.Nodes[id].Parent
				trigger, hasTrigger = fiveMTriggerForCall(doc, callID)
			}
			addEvent := func(name, detail, sortText string) {
				if name == "" || name == "*" {
					return
				}

				if _, exists := seen[name]; !exists && hasTrigger {
					trigger.Name = name
					if signatures := s.fiveMTriggerSignatures(doc, callID, trigger, callName); len(signatures) > 0 {
						detail += " — " + signatures[0].Label
					}
				}
				index, _ := addCompletion(name, FieldCompletion, detail, false, sortText, name, PlainTextTextFormat)
				if builtin, ok := lookupFiveMBuiltinEvent(name); ok {
					items[index].Documentation = new(s.completionContent(builtinEventDocumentation(builtin, s.locale)))
				}
			}

			builtinAllowed := func(subset string) bool {
				switch callName {
				case "TriggerServerEvent":
					return subset == "SERVER" || subset == "SHARED"
				case "TriggerClientEvent":
					return subset == "CLIENT" || subset == "SHARED"
				default:
					return true
				}
			}

			for name, builtin := range EventsBuiltin {
				if builtinAllowed(builtin.Subset) {
					addEvent(name, fmt.Sprintf(s.message("event.kind.builtin"), builtin.Subset), "0")
				}
			}

			discoveredAllowed := func(d *Document, ev FiveMEventInfo) bool {
				switch callName {
				case "TriggerServerEvent", "TriggerClientEvent":
					if ev.Kind != FiveMEventAddHandler && ev.Kind != FiveMEventRegisterNet {
						return false
					}

					profile := s.getDocumentFiveMProfile(d)
					env := profile.Env()
					if callName == "TriggerServerEvent" {
						return env == EnvServer || env == EnvShared
					}

					return env == EnvClient || env == EnvShared
				default:
					return true
				}
			}

			eventDetail := func(ev FiveMEventInfo) string {
				switch ev.Kind {
				case FiveMEventAddHandler:
					return s.message("event.kind.handler")
				case FiveMEventRegisterNet:
					return s.message("event.kind.network-handler")
				case FiveMEventTriggerLocal:
					return s.message("event.kind.local-trigger")
				case FiveMEventTriggerServer:
					return s.message("event.kind.server-trigger")
				case FiveMEventTriggerClient:
					return s.message("event.kind.client-trigger")
				default:
					return s.message("event.kind.event")
				}
			}

			for _, kind := range []FiveMEventKind{FiveMEventRegisterNet, FiveMEventAddHandler, FiveMEventTriggerLocal, FiveMEventTriggerServer, FiveMEventTriggerClient} {
				for _, d := range s.Documents {
					if d == nil {
						continue
					}

					for _, ev := range d.FiveMEvents {
						if ev.Kind == kind && discoveredAllowed(d, ev) {
							addEvent(ev.Name, eventDetail(ev), "1")
						}
					}
				}
			}
		}

		addFiveMEventCompletions()
		for _, adapter := range s.FrameworkAdapters {
			for _, symbol := range adapter.Symbols {
				if symbol.Kind != "event" && symbol.Kind != "export" {
					continue
				}
				addCompletion(symbol.Name, FieldCompletion, symbol.Detail, false, "1", symbol.Name, PlainTextTextFormat)
			}
		}

		// Attach Data to enable completionItem/resolve.
		for i := range items {
			items[i].Data = completionData
		}

		WriteMessage(s.Writer, Response{
			RPC: "2.0",
			ID:  req.ID,
			Result: CompletionList{
				IsIncomplete: false,
				Items:        items,
			},
		})

		return
	}

	buildFuncSnippet := func(label string, dDoc *Document, valID ast.NodeID, isMethod bool) (string, InsertTextFormat) {
		if !s.SuggestFunctionParams || valID == ast.InvalidNode || dDoc == nil {
			return label, PlainTextTextFormat
		}

		node := dDoc.Tree.Nodes[valID]
		if node.Kind != ast.KindFunctionExpr {
			return label, PlainTextTextFormat
		}

		if node.Count == 0 {
			luadoc := dDoc.GetLuaDoc(valID)

			if luadoc != nil && len(luadoc.Params) > 0 {
				var params []string

				snippetIdx := 1

				for _, p := range luadoc.Params {
					if isMethod && snippetIdx == 1 && p.Name == "self" {
						continue
					}

					if p.Name == "..." {
						params = append(params, fmt.Sprintf("${%d:...}", snippetIdx))
					} else {
						params = append(params, fmt.Sprintf("${%d:%s}", snippetIdx, p.Name))
					}

					snippetIdx++
				}

				return fmt.Sprintf("%s(%s)", label, strings.Join(params, ", ")), SnippetTextFormat
			}
		}

		var params []string

		snippetIdx := 1

		for i := uint32(0); i < node.Count; i++ {
			if node.Extra+uint32(i) >= uint32(len(dDoc.Tree.ExtraList)) {
				continue
			}

			pID := dDoc.Tree.ExtraList[node.Extra+uint32(i)]
			if int(pID) >= len(dDoc.Tree.Nodes) {
				continue
			}

			pNode := dDoc.Tree.Nodes[pID]
			if pNode.Start > pNode.End || pNode.End > uint32(len(dDoc.Source())) {
				continue
			}

			pName := ast.String(dDoc.nodeSource(pID))
			if pName == "" {
				continue
			}

			if isMethod && i == 0 && pName == "self" {
				continue
			}

			if pName == "..." {
				params = append(params, fmt.Sprintf("${%d:...}", snippetIdx))
			} else {
				params = append(params, fmt.Sprintf("${%d:%s}", snippetIdx, pName))
			}

			snippetIdx++
		}

		return fmt.Sprintf("%s(%s)", label, strings.Join(params, ", ")), SnippetTextFormat
	}

	currID := doc.Tree.NodeAt(offset)
	if s.hasFiveMExportBridge(doc) && currID != ast.InvalidNode {
		currNode := doc.Tree.Nodes[currID]
		if currNode.Kind == ast.KindString {
			pID := currNode.Parent
			if pID != ast.InvalidNode {
				pNode := doc.Tree.Nodes[pID]
				if pNode.Kind == ast.KindIndexExpr && pNode.Right == currID {
					if doc.Tree.Nodes[pNode.Left].Kind == ast.KindIdent {
						identName := doc.Source()[doc.Tree.Nodes[pNode.Left].Start:doc.Tree.Nodes[pNode.Left].End]
						if bytes.Equal(identName, []byte("exports")) && doc.referenceAt(pNode.Left) == ast.InvalidNode {
							for _, name := range s.getFiveMResourceNames() {
								addCompletion(name, FieldCompletion, s.message("completion.resource"), false, "1", name, PlainTextTextFormat)
							}

							// Attach Data to enable completionItem/resolve.
							for i := range items {
								items[i].Data = completionData
							}

							WriteMessage(s.Writer, Response{
								RPC: "2.0",
								ID:  req.ID,
								Result: CompletionList{
									IsIncomplete: false,
									Items:        items,
								},
							})

							return
						}
					}
				}
			}
		}
	}

	if params.Context != nil && params.Context.TriggerKind == 2 &&
		(params.Context.TriggerCharacter == "\"" || params.Context.TriggerCharacter == "'" || params.Context.TriggerCharacter == "`") {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: CompletionList{Items: []CompletionItem{}}})
		return
	}

	var (
		recName  []byte
		isMember bool
		isColon  bool
		endId    int
	)

	i := int(offset) - 1

	for i >= 0 {
		c := doc.Source()[i]

		isIdentChar := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'

		if !isIdentChar {
			break
		}

		i--
	}

	for i >= 0 {
		c := doc.Source()[i]

		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i--
		} else {
			break
		}
	}

	if i >= 0 && (doc.Source()[i] == '.' || doc.Source()[i] == ':') {
		isMember = true
		isColon = doc.Source()[i] == ':'

		i--

		for i >= 0 {
			c := doc.Source()[i]

			if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
				i--
			} else {
				break
			}
		}

		endId = i + 1

		for i >= 0 {
			c := doc.Source()[i]

			if c == ']' {
				bracketDepth := 1

				i--

				for i >= 0 {
					if doc.Source()[i] == ']' {
						bracketDepth++
					} else if doc.Source()[i] == '[' {
						bracketDepth--

						if bracketDepth == 0 {
							break
						}
					}

					i--
				}

				if i >= 0 {
					i-- // step over '['
				}

				continue
			}

			isIdentChar := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.'

			if !isIdentChar {
				break
			}

			i--
		}

		startId := i + 1

		if startId < endId {
			recName = doc.Source()[startId:endId]
		}
	}

	s.Log.Printf(s.message("log.completion"), offset, isMember, ast.String(recName))

	if isMember {
		var (
			recHash  uint64
			rootName []byte
		)

		addFiveMResourceExportCompletions := func(resObj *FiveMResource) {
			if resObj == nil {
				return
			}

			for _, exp := range s.getFiveMResourceExportNames(resObj) {
				defs, _ := s.getFiveMResourceExportDefinitions(resObj, exp)

				detail := s.message("completion.lua_export")
				switch {
				case slices.Contains(resObj.ClientExports, exp):
					detail = s.message("completion.client_export")
				case slices.Contains(resObj.ServerExports, exp):
					detail = s.message("completion.server_export")
				}

				insertText := exp
				insertFormat := PlainTextTextFormat

				if len(defs) > 0 {
					if targetDoc, ok := s.Documents[defs[0].URI]; ok {
						if funcValID := targetDoc.getAssignedValue(defs[0].NodeID); funcValID != ast.InvalidNode {
							insertText, insertFormat = buildFuncSnippet(exp, targetDoc, funcValID, isColon)
						}
					}
				}

				addCompletion(exp, FunctionCompletion, detail, false, "1", insertText, insertFormat)
			}
		}

		if len(recName) > 0 {
			recHash = ast.HashBytes(recName)

			for i, c := range recName {
				if c == '.' || c == ':' || c == '[' {
					rootName = recName[:i]

					break
				}
			}

			if rootName == nil {
				rootName = recName
			}
		}

		recNodeID := doc.Tree.NodeAt(uint32(endId - 1))
		if recNodeID != ast.InvalidNode {
			pID := doc.Tree.Nodes[recNodeID].Parent
			if pID != ast.InvalidNode {
				pNode := doc.Tree.Nodes[pID]
				if (pNode.Kind == ast.KindMemberExpr || pNode.Kind == ast.KindMethodCall) && pNode.Right == recNodeID {
					recNodeID = pID
				}
			}
		}

		var recDef = ast.InvalidNode

		if len(rootName) > 0 {
			scopeOffset := offset
			if endId > 0 {
				scopeOffset = uint32(endId - 1)
			}

			for name, defID := range doc.LocalsAt(scopeOffset) {
				if bytes.Equal(name, rootName) {
					recDef = defID

					break
				}
			}

			if recDef == ast.InvalidNode {
				var latestEnd uint32

				for _, defID := range doc.Resolver.LocalDefs {
					if defID == ast.InvalidNode || int(defID) >= len(doc.Tree.Nodes) {
						continue
					}

					defNode := doc.Tree.Nodes[defID]
					if defNode.End > scopeOffset || defNode.Start > defNode.End || defNode.End > uint32(len(doc.Source())) {
						continue
					}

					if defNode.End >= latestEnd && bytes.Equal(doc.Source()[defNode.Start:defNode.End], rootName) {
						recDef = defID
						latestEnd = defNode.End
					}
				}
			}
		}

		if recNodeID != ast.InvalidNode {
			if resObj, _ := s.resolveFiveMExportResource(doc, recNodeID); resObj != nil {
				addFiveMResourceExportCompletions(resObj)
			} else if s.hasFiveMExportBridge(doc) && len(rootName) > 0 && bytes.Equal(rootName, []byte("exports")) && recDef == ast.InvalidNode {
				for _, name := range s.getFiveMResourceNames() {
					if s.isValidIdentifier(name) {
						addCompletion(name, FieldCompletion, s.message("completion.resource"), false, "1", name, PlainTextTextFormat)
					}
				}
			}
		}

		var modHash uint64

		if recDef != ast.InvalidNode {
			valID := doc.getAssignedValue(recDef)

			modName := s.getRequireModName(doc, valID)
			if modName != "" {
				targetDoc := s.resolveModule(uri, modName)
				if targetDoc != nil {
					modHash = ast.HashBytesConcat([]byte("module:"), nil, []byte(targetDoc.URI))
				}
			}
		}

		if s.hasFiveMExportBridge(doc) && len(rootName) > 0 && bytes.Equal(rootName, []byte("exports")) && recDef == ast.InvalidNode {
			var exportRes string

			if bytes.HasPrefix(recName, []byte("exports[")) && bytes.HasSuffix(recName, []byte("]")) {
				inner := recName[8 : len(recName)-1]

				exportRes = unquoteLuaString(string(inner))
			} else if bytes.HasPrefix(recName, []byte("exports.")) {
				exportRes = string(recName[8:])
			}

			if exportRes != "" {
				if resObj := s.resolveFiveMResource(exportRes); resObj != nil {
					addFiveMResourceExportCompletions(resObj)
				}
			} else if bytes.Equal(recName, []byte("exports")) {
				for _, name := range s.getFiveMResourceNames() {
					if s.isValidIdentifier(name) {
						addCompletion(name, FieldCompletion, s.message("completion.resource"), false, "1", name, PlainTextTextFormat)
					}
				}
			}
		}

		for _, fd := range doc.Resolver.FieldDefs {
			if recHash != 0 && fd.ReceiverHash == recHash && (recDef == ast.InvalidNode || fd.ReceiverDef == recDef) {
				node := doc.Tree.Nodes[fd.NodeID]

				kind := FieldCompletion
				label := ast.String(doc.Source()[node.Start:node.End])
				insertText := label
				insertFormat := PlainTextTextFormat

				valID := doc.getAssignedValue(fd.NodeID)
				if valID != ast.InvalidNode && doc.Tree.Nodes[valID].Kind == ast.KindFunctionExpr {
					kind = FunctionCompletion

					insertText, insertFormat = buildFuncSnippet(label, doc, valID, isColon)
				}

				isDep, _ := doc.HasDeprecatedTag(fd.NodeID)

				addCompletion(label, kind, s.message("completion.field"), isDep, "1", insertText, insertFormat)
			}
		}

		validRecs := make(map[uint64]bool)
		classFieldPriority := make(map[uint64]int)
		classFieldOrder := make(map[uint64]int)
		nextClassFieldOrder := 0

		currRec := recHash

		for i := 0; i < 10 && currRec != 0; i++ {
			validRecs[currRec] = true

			currRec = s.getGlobalAlias(doc, currRec)
		}

		if modHash != 0 {
			validRecs[modHash] = true
		}

		var recType TypeSet
		var scopedClassFields []LuaDocClassFieldLookup
		var scopedClassVisibility []bool
		var scopedClassAliases map[uint64]uint64

		if recNodeID != ast.InvalidNode {
			recType = doc.InferType(recNodeID)
		}

		if recType.CustomName == "" && recType.Basics == TypeUnknown && recDef != ast.InvalidNode {
			recType = doc.InferType(recDef)
		}

		if recType.CustomName != "" {
			className := luaDocGenericClassName(recType.CustomName)
			classLookupDoc := doc
			if recType.DeclURI != "" && recType.DeclURI != doc.URI {
				if owner := s.Documents[recType.DeclURI]; owner != nil {
					classLookupDoc = s.fiveMTableVisibilityDoc(owner, doc)
				}
			}
			type classAtDepth struct {
				name  string
				depth int
			}
			queue := []classAtDepth{{name: className}}
			if s.GlobalIndex != nil {
				resource, scope := s.globalIndexContext(classLookupDoc)
				hierarchy := s.GlobalIndex.LookupLuaDocClassHierarchy(resource, scope, className)
				scopedClassFields = s.luaDocClassFields(resource, scope, className, hierarchy)
				scopedClassVisibility = s.luaDocClassFieldReachability(classLookupDoc, hierarchy)
				for _, class := range hierarchy {
					classHash := ast.HashBytes([]byte(class.Name))
					if tableHash, _ := s.luaDocClassTableAlias(class.Entry); tableHash != 0 {
						if scopedClassAliases == nil {
							scopedClassAliases = make(map[uint64]uint64)
						}
						scopedClassAliases[classHash] = tableHash
					}
					if class.Name != className {
						queue = append(queue, classAtDepth{name: class.Name, depth: class.Depth})
					}
				}
			}
			visitedClasses := make(map[string]struct{})

			for len(queue) > 0 {
				current := queue[0]
				queue = queue[1:]
				if current.name == "" {
					continue
				}
				if _, seen := visitedClasses[current.name]; seen {
					continue
				}
				visitedClasses[current.name] = struct{}{}

				classHash := ast.HashBytes([]byte(current.name))
				if _, exists := classFieldOrder[classHash]; !exists {
					classFieldOrder[classHash] = nextClassFieldOrder
					nextClassFieldOrder++
				}
				classFieldPriority[classHash] = current.depth

				validRecs[classHash] = true

				// Follow table aliases: when a @type annotation maps a class name
				// to a table path (e.g. @type Account → Core.Account), add the
				// table path's hash so colon methods indexed under that path are
				// included in completion results.
				if tableHash := scopedClassAliases[classHash]; tableHash != 0 {
					validRecs[tableHash] = true
					if _, exists := classFieldOrder[tableHash]; !exists {
						classFieldOrder[tableHash] = classFieldOrder[classHash]
					}
					classFieldPriority[tableHash] = current.depth
				}

				if s.GlobalIndex != nil {
					continue
				}
				classEntry := s.inferFirstGlobalSymbolEntry(doc, 0, classHash)
				if classEntry == nil {
					continue
				}
				for _, parent := range symbolParents(classEntry) {
					queue = append(queue, classAtDepth{name: parent, depth: current.depth + 1})
				}
			}
		}

		addFieldsFromTable := func(tDoc *Document, tableID ast.NodeID, detail string) {
			if tDoc == nil || tDoc.Tree == nil || len(tDoc.Source()) == 0 || tableID == ast.InvalidNode || int(tableID) >= len(tDoc.Tree.Nodes) {
				return
			}

			tableNode := tDoc.Tree.Nodes[tableID]
			if tableNode.Kind != ast.KindTableExpr {
				return
			}
			fieldOffset := ^uint32(0)
			if tDoc == doc {
				fieldOffset = offset
			}

			// 1. Fields inside the table literal
			for i := uint32(0); i < tableNode.Count; i++ {
				if tableNode.Extra+uint32(i) >= uint32(len(tDoc.Tree.ExtraList)) {
					continue
				}

				fieldID := tDoc.Tree.ExtraList[tableNode.Extra+uint32(i)]
				if int(fieldID) >= len(tDoc.Tree.Nodes) {
					continue
				}

				field := tDoc.Tree.Nodes[fieldID]
				if field.Left == ast.InvalidNode || int(field.Left) >= len(tDoc.Tree.Nodes) {
					continue
				}
				var label string
				switch field.Kind {
				case ast.KindRecordField:
					if tDoc.Tree.Nodes[field.Left].Kind == ast.KindIdent {
						label = ast.String(tDoc.nodeSource(field.Left))
					}
				case ast.KindIndexField:
					if key, ok := tDoc.evalNode(field.Left, 0); ok && key.kind == ast.KindString && s.isValidIdentifier(key.str) {
						label = key.str
					}
				}
				if label == "" {
					continue
				}
				kind := FieldCompletion
				insertText := label
				insertFormat := PlainTextTextFormat
				valID := tDoc.metatableFieldValueAt(tableID, label, fieldOffset)
				if valID == ast.InvalidNode || int(valID) >= len(tDoc.Tree.Nodes) || tDoc.Tree.Nodes[valID].Kind == ast.KindNil {
					continue
				}
				if tDoc.Tree.Nodes[valID].Kind == ast.KindFunctionExpr {
					kind = FunctionCompletion
					insertText, insertFormat = buildFuncSnippet(label, tDoc, valID, isColon)
				}
				isDep, _ := tDoc.HasDeprecatedTag(field.Left)
				addCompletion(label, kind, detail, isDep, "1", insertText, insertFormat)
			}

			// 2. Fields assigned to this table later (via its local definition)
			recDef := tDoc.getDefForValue(tableID)
			if recDef != ast.InvalidNode {
				recName := tDoc.nodeSource(recDef)
				if len(recName) == 0 {
					return
				}

				recHash := ast.HashBytes(recName)

				for _, fd := range tDoc.Resolver.FieldDefs {
					if fd.ReceiverDef == recDef && fd.ReceiverHash == recHash {
						label := ast.String(tDoc.nodeSource(fd.NodeID))
						if label == "" {
							continue
						}

						kind := FieldCompletion
						insertText := label
						insertFormat := PlainTextTextFormat

						valID := tDoc.metatableFieldValueAt(tableID, label, fieldOffset)
						if valID == ast.InvalidNode || int(valID) >= len(tDoc.Tree.Nodes) || tDoc.Tree.Nodes[valID].Kind == ast.KindNil {
							continue
						}
						if tDoc.Tree.Nodes[valID].Kind == ast.KindFunctionExpr {
							kind = FunctionCompletion
							insertText, insertFormat = buildFuncSnippet(label, tDoc, valID, isColon)
						}

						isDep, _ := tDoc.HasDeprecatedTag(fd.NodeID)

						addCompletion(label, kind, detail, isDep, "1", insertText, insertFormat)
					}
				}
				for label := range tDoc.metatableFieldWrites().fieldWrites[recDef] {
					if !s.isValidIdentifier(label) {
						continue
					}
					valueID := tDoc.metatableFieldValueAt(tableID, label, fieldOffset)
					if valueID == ast.InvalidNode || int(valueID) >= len(tDoc.Tree.Nodes) || tDoc.Tree.Nodes[valueID].Kind == ast.KindNil {
						continue
					}
					kind, insertText, format := FieldCompletion, label, PlainTextTextFormat
					if tDoc.Tree.Nodes[valueID].Kind == ast.KindFunctionExpr {
						kind = FunctionCompletion
						insertText, format = buildFuncSnippet(label, tDoc, valueID, isColon)
					}
					addCompletion(label, kind, detail, false, "1", insertText, format)
				}

			}
		}

		if recType.DeclNode != ast.InvalidNode {
			declDoc := doc
			if recType.DeclURI != "" && recType.DeclURI != doc.URI {
				declDoc = s.Documents[recType.DeclURI]
			}

			if declDoc != nil {
				addFieldsFromTable(declDoc, recType.DeclNode, s.message("completion.field"))
			}
		}
		for _, variant := range recType.Alternatives {
			if variant.DeclNode != ast.InvalidNode {
				declDoc := doc
				if variant.DeclURI != "" && variant.DeclURI != doc.URI {
					declDoc = s.Documents[variant.DeclURI]
				}
				addFieldsFromTable(declDoc, variant.DeclNode, s.message("completion.possible_field"))
			}
			if variant.CustomName != "" {
				validRecs[ast.HashBytes([]byte(luaDocGenericClassName(variant.CustomName)))] = true
			}
		}

		if recType.MetaNode != ast.InvalidNode {
			metaDoc := doc
			if recType.MetaURI != "" && recType.MetaURI != doc.URI {
				metaDoc = s.Documents[recType.MetaURI]
			}

			visited := make(map[metatableVisit]struct{})
			metaID := recType.MetaNode
			for metaDoc != nil && metaID != ast.InvalidNode {
				key := metatableVisit{uri: metaDoc.URI, node: metaID}
				if _, ok := visited[key]; ok {
					break
				}
				visited[key] = struct{}{}
				lookupOffset := ^uint32(0)
				if metaDoc == doc {
					lookupOffset = offset
				}
				indexType := metaDoc.completionIndexTypeAt(metaID, lookupOffset)
				if indexType.DeclNode != ast.InvalidNode {
					indexDoc := metaDoc
					if indexType.DeclURI != "" && indexType.DeclURI != metaDoc.URI {
						indexDoc = s.Documents[indexType.DeclURI]
					}
					if indexDoc != nil {
						addFieldsFromTable(indexDoc, indexType.DeclNode, s.message("completion.metatable_field"))
					}
				}
				metaID = indexType.MetaNode
				if indexType.MetaURI != "" && indexType.MetaURI != metaDoc.URI {
					metaDoc = s.Documents[indexType.MetaURI]
				}
			}
		}

		addGlobalFieldCompletion := func(sym GlobalSymbol) bool {
			if symDoc, ok := s.Documents[sym.URI]; ok {
				kind := FieldCompletion
				label := ast.String(symDoc.nodeSource(sym.NodeID))
				if label == "" {
					label = sym.Name
					if separator := strings.LastIndexByte(label, '.'); separator >= 0 {
						label = label[separator+1:]
					}
					if label == "" {
						return false
					}
				}
				insertText := label
				insertFormat := PlainTextTextFormat

				valID := symDoc.getAssignedValue(sym.NodeID)
				if valID != ast.InvalidNode && symDoc.Tree.Nodes[valID].Kind == ast.KindFunctionExpr {
					kind = FunctionCompletion

					insertText, insertFormat = buildFuncSnippet(label, symDoc, valID, isColon)
				}

				isDep, _ := symDoc.HasDeprecatedTag(sym.NodeID)

				sortGroup := "2"
				if sym.URI == uri {
					sortGroup = "1"
				}

				addCompletion(label, kind, s.message("completion.field"), isDep, sortGroup, insertText, insertFormat)

				return true
			}

			return false
		}

		// A callback can pass a resource-global table to another resource.
		// Resolve its fields in the declaring resource, where subsequent scripts
		// can extend the table, rather than in the consumer's global scope.
		if recType.DeclURI != doc.URI {
			if declDoc, receiver := s.fiveMTableGlobalOwner(recType); declDoc != nil && receiver != 0 {
				for _, key := range s.GlobalIndex.FieldKeysForReceivers(map[uint64]bool{receiver: true}) {
					for _, sym := range s.visibleGlobalSymbolsFromEntries(s.fiveMTableVisibilityDoc(declDoc, doc), s.GlobalIndex.SymbolsByHash(key), 0) {
						addGlobalFieldCompletion(sym)
					}
				}
			}
		}
		for _, variant := range recType.Alternatives {
			if variant.CustomName != "" && variant.DeclURI != "" && s.GlobalIndex != nil {
				if owner := s.Documents[variant.DeclURI]; owner != nil {
					view := s.fiveMTableVisibilityDoc(owner, doc)
					resource, scope := s.globalIndexContext(view)
					className := luaDocGenericClassName(variant.CustomName)
					hierarchy := s.GlobalIndex.LookupLuaDocClassHierarchy(resource, scope, className)
					reachable := s.luaDocClassFieldReachability(view, hierarchy)
					for _, field := range s.luaDocClassFields(resource, scope, className, hierarchy) {
						if field.Entry != nil && s.canSeeLuaDocClassFieldLookup(s.Documents[field.Entry.URI], field, reachable) {
							addGlobalFieldCompletion(GlobalSymbol{URI: field.Entry.URI, Name: string(field.Entry.Name), NodeID: field.Entry.NodeID})
						}
					}
				}
			}
			if variant.DeclURI == doc.URI {
				continue
			}
			if declDoc, receiver := s.fiveMTableGlobalOwner(variant); declDoc != nil && receiver != 0 {
				for _, key := range s.GlobalIndex.FieldKeysForReceivers(map[uint64]bool{receiver: true}) {
					for _, sym := range s.visibleGlobalSymbolsFromEntries(s.fiveMTableVisibilityDoc(declDoc, doc), s.GlobalIndex.SymbolsByHash(key), 0) {
						addGlobalFieldCompletion(sym)
					}
				}
			}
		}

		var fieldKeys []GlobalKey
		if s.GlobalIndex != nil {
			fieldKeys = s.GlobalIndex.FieldKeysForReceivers(validRecs)
		}

		// addCompletion keeps the first item for a label, so visit nearer class
		// declarations before inherited ones to preserve field shadowing.
		slices.SortStableFunc(fieldKeys, func(a, b GlobalKey) int {
			aPriority, aOK := classFieldPriority[a.ReceiverHash]
			bPriority, bOK := classFieldPriority[b.ReceiverHash]
			if aOK && bOK {
				if aPriority != bPriority {
					return aPriority - bPriority
				}
				aOrder, aHasOrder := classFieldOrder[a.ReceiverHash]
				bOrder, bHasOrder := classFieldOrder[b.ReceiverHash]
				if aHasOrder && bHasOrder {
					return aOrder - bOrder
				}
				return 0
			}
			if aOK {
				return -1
			}
			if bOK {
				return 1
			}
			return 0
		})

		for _, key := range fieldKeys {
			if s.GlobalIndex != nil {
				if _, scoped := classFieldOrder[key.ReceiverHash]; scoped {
					continue
				}
				_ = slices.ContainsFunc(s.visibleGlobalSymbolsFromEntries(doc, s.GlobalIndex.SymbolsByHash(key), 1), addGlobalFieldCompletion)
			}
		}

		if s.GlobalIndex != nil && len(scopedClassFields) > 0 {
			for _, field := range scopedClassFields {
				if field.Entry == nil {
					continue
				}
				fieldDoc := s.Documents[field.Entry.URI]
				if fieldDoc == nil || !s.canSeeLuaDocClassFieldLookup(fieldDoc, field, scopedClassVisibility) {
					continue
				}
				addGlobalFieldCompletion(GlobalSymbol{URI: field.Entry.URI, Name: string(field.Entry.Name), NodeID: field.Entry.NodeID})
			}
		}
	} else {
		locals := doc.LocalsAt(offset)
		var globalEntries []*SymbolEntry
		if s.GlobalIndex != nil {
			for _, entry := range s.GlobalIndex.AllSymbols() {
				globalEntries = append(globalEntries, entry)
			}
		}
		capacity := len(items) + 64 + len(luaKeywords) + len(globalEntries)
		if capacity > 8192 {
			capacity = 8192
		}
		if capacity > cap(items) {
			reserved := make([]CompletionItem, len(items), capacity)
			copy(reserved, items)
			items = reserved
		}

		for name, defID := range locals {
			isDep, _ := doc.HasDeprecatedTag(defID)

			kind := VariableCompletion
			label := ast.String(name)
			insertText := label
			insertFormat := PlainTextTextFormat

			valID := doc.getAssignedValue(defID)
			if valID != ast.InvalidNode && doc.Tree.Nodes[valID].Kind == ast.KindFunctionExpr {
				kind = FunctionCompletion

				insertText, insertFormat = buildFuncSnippet(label, doc, valID, false)
			}

			addCompletion(label, kind, s.message("completion.local"), isDep, "0", insertText, insertFormat)
		}

		addGlobalNameCompletion := func(sym GlobalSymbol) bool {
			if symDoc, ok := s.Documents[sym.URI]; ok {
				node := symDoc.Tree.Nodes[sym.NodeID]

				if node.Kind == ast.KindIdent || node.Kind == ast.KindMethodName {
					kind := VariableCompletion
					label := ast.String(symDoc.nodeSource(sym.NodeID))
					if label == "" {
						return false
					}
					insertText := label
					insertFormat := PlainTextTextFormat

					valID := symDoc.getAssignedValue(sym.NodeID)

					if valID != ast.InvalidNode && symDoc.Tree.Nodes[valID].Kind == ast.KindFunctionExpr {
						kind = FunctionCompletion

						insertText, insertFormat = buildFuncSnippet(label, symDoc, valID, false)
					}

					isDep, _ := symDoc.HasDeprecatedTag(sym.NodeID)
					nativeMeta, isNative := fiveMNativeMetadataFor(symDoc, sym.NodeID)
					detail := s.message("completion.global")
					if isNative {
						detail = fiveMNativeDetail(nativeMeta, s.locale)
					}

					sortGroup := "2"
					if sym.URI == uri {
						sortGroup = "1"
					}

					itemIndex, _ := addCompletion(label, kind, detail, isDep, sortGroup, insertText, insertFormat)
					if isNative {
						items[itemIndex].Documentation = new(s.completionContent(fiveMNativeDocumentation(nativeMeta, s.locale)))
					}

					return true
				}
			}

			return false
		}

		if s.GlobalIndex != nil {
			for _, entry := range globalEntries {
				if entry == nil || entry.Key.ReceiverHash != 0 || entry.Key.PropHash == 0 {
					continue
				}

				if tgtDoc, ok := s.Documents[entry.URI]; !ok || !s.canSeeSymbol(doc, tgtDoc) {
					continue
				}

				addGlobalNameCompletion(globalSymbolFromEntry(entry))
			}
		}

		for _, kw := range luaKeywords {
			addCompletion(kw, KeywordCompletion, s.message("completion.keyword"), false, "3", kw, PlainTextTextFormat)
		}

		// Framework packs are opt-in metadata. Keep them out of the resolver and
		// only offer their conservative names alongside ordinary globals.
		for _, adapter := range adapterCompletions(s.FrameworkAdapters) {
			addCompletion(adapter.Label, adapter.Kind, s.frameworkCompletionDetail(adapter.Detail), false, "2", adapter.Label, PlainTextTextFormat)
		}

		currID := doc.Tree.NodeAt(offset)
		if s.hasFiveMExportBridge(doc) && currID != ast.InvalidNode {
			currNode := doc.Tree.Nodes[currID]
			if currNode.Kind == ast.KindString {
				pID := currNode.Parent
				if pID != ast.InvalidNode {
					pNode := doc.Tree.Nodes[pID]
					if pNode.Kind == ast.KindIndexExpr && pNode.Right == currID {
						if int(pNode.Left) < len(doc.Tree.Nodes) && doc.Tree.Nodes[pNode.Left].Kind == ast.KindIdent {
							identName := doc.Source()[doc.Tree.Nodes[pNode.Left].Start:doc.Tree.Nodes[pNode.Left].End]
							if bytes.Equal(identName, []byte("exports")) && doc.referenceAt(pNode.Left) == ast.InvalidNode {
								for _, name := range s.getFiveMResourceNames() {
									addCompletion(name, FieldCompletion, s.message("completion.resource"), false, "1", name, PlainTextTextFormat)
								}
							}
						}
					}
				}
			}
		}
	}

	// Attach Data to enable completionItem/resolve.
	for i := range items {
		items[i].Data = completionData
	}

	WriteMessage(s.Writer, Response{
		RPC: "2.0",
		ID:  req.ID,
		Result: CompletionList{
			IsIncomplete: false,
			Items:        items,
		},
	})
}

// handleCompletionResolve resolves additional information for a completion item
// that was not populated during the initial completion request.
func (s *Server) handleCompletionResolve(req Request) {
	var item CompletionItem

	if err := json.Unmarshal(req.Params, &item); err != nil {
		return
	}

	// If item carries Data with uri, look up the symbol and resolve documentation.
	if data, ok := item.Data.(map[string]any); ok {
		uri, _ := data["uri"].(string)

		if uri != "" && item.Documentation == nil {
			doc, ok := s.Documents[uri]
			if !ok {
				WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: item})

				return
			}

			// Find the definition matching this label in the document.
			defID := findDefinitionByLabel(doc, item.Label)
			if defID != ast.InvalidNode {
				luadoc := doc.GetLuaDoc(defID)
				if luadoc != nil && luadoc.Description != "" {
					item.Documentation = &MarkupContent{
						Kind:  "markdown",
						Value: s.stdlibDocumentation(doc, luadoc.Description),
					}
				}
			}
		}
	}

	WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: item})
}

// findDefinitionByLabel scans the document for an identifier matching label that is
// a definition (referenceAt returns itself). Used by completionItem/resolve.
func findDefinitionByLabel(doc *Document, label string) ast.NodeID {
	target := []byte(label)

	for i := ast.NodeID(1); i < ast.NodeID(len(doc.Tree.Nodes)); i++ {
		node := doc.Tree.Nodes[i]
		if node.Kind != ast.KindIdent {
			continue
		}

		idBytes := doc.Source()[node.Start:node.End]
		if !bytes.Equal(idBytes, target) {
			continue
		}

		// Check if this node is a definition (referenceAt returns itself).
		if doc.referenceAt(i) == i {
			return i
		}
	}

	return ast.InvalidNode
}

func (s *Server) handleSignatureHelp(req Request) {
	var params SignatureHelpParams

	err := json.Unmarshal(req.Params, &params)
	if err != nil {
		return
	}

	uri := s.normalizeURI(params.TextDocument.URI)

	doc, ok := s.Documents[uri]
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	offset := doc.Tree.Offset(params.Position.Line, params.Position.Character)

	var (
		isComment bool
		low       int
		high      = len(doc.Tree.Comments)
	)

	for low < high {
		mid := int(uint(low+high) >> 1)

		c := doc.Tree.Comments[mid]
		if c.End < offset {
			low = mid + 1
		} else if c.Start > offset {
			high = mid
		} else {
			isComment = true

			break
		}
	}

	if isComment {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	var callID = ast.InvalidNode

	curr := doc.Tree.NodeAt(offset)

	for curr != ast.InvalidNode && int(curr) < len(doc.Tree.Nodes) {
		node := doc.Tree.Nodes[curr]

		if node.Kind == ast.KindBlock || node.Kind == ast.KindFunctionExpr {
			break
		}

		if node.Kind == ast.KindCallExpr || node.Kind == ast.KindMethodCall {
			if int(node.Left) < len(doc.Tree.Nodes) && offset > doc.Tree.Nodes[node.Left].End {
				callID = curr

				break
			}
		}

		curr = node.Parent
	}

	if callID == ast.InvalidNode {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	callNode := doc.Tree.Nodes[callID]

	var funcIdentID ast.NodeID

	if callNode.Kind == ast.KindMethodCall {
		funcIdentID = callNode.Right
	} else {
		funcIdentID = callNode.Left
	}

	if funcIdentID == ast.InvalidNode || int(funcIdentID) >= len(doc.Tree.Nodes) {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	funcName := ctxDisplayNameForSignature(doc, funcIdentID)
	exportRes := ""
	if callNode.Kind == ast.KindMethodCall {
		exportRes = s.getFiveMExportResource(doc, callNode.Left)
	}

	funcNode := doc.Tree.Nodes[funcIdentID]
	resolveOffset := funcNode.Start
	if funcNode.Kind == ast.KindMemberExpr && funcNode.Right != ast.InvalidNode && int(funcNode.Right) < len(doc.Tree.Nodes) {
		resolveOffset = doc.Tree.Nodes[funcNode.Right].Start
	}
	ctx := s.resolveSymbolAt(uri, resolveOffset)
	if ctx == nil && exportRes == "" && !doc.InferType(funcIdentID).IsCallable() {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	if ctx == nil {
		ctx = &SymbolContext{DisplayName: funcName}
	}

	if ctx.DisplayName == "" {
		ctx.DisplayName = funcName
	}

	var defs []GlobalSymbol

	if len(ctx.GlobalDefs) > 0 {
		defs = ctx.GlobalDefs
	} else if ctx.TargetDefID != ast.InvalidNode {
		defs = []GlobalSymbol{{URI: ctx.TargetURI, NodeID: ctx.TargetDefID}}
	}

	if len(defs) == 0 && exportRes != "" {
		defs = s.lookupFiveMExportDefs(doc, exportRes, funcName)
	}

	isCallMetamethod := false
	if callNode.Kind == ast.KindCallExpr {
		callable := doc.InferType(callNode.Left)
		metaDoc := doc
		if callable.MetaURI != "" && callable.MetaURI != doc.URI {
			metaDoc = s.Documents[callable.MetaURI]
		}
		if metaDoc != nil && callable.MetaNode != ast.InvalidNode {
			lookupOffset := metatableOffsetForDocument(doc, metaDoc, offset)
			value := metaDoc.metatableFieldValueAt(callable.MetaNode, "__call", lookupOffset)
			if value != ast.InvalidNode {
				functionDoc, functionID := metaDoc.resolveMetatableIndexValue(value)
				if functionDoc != nil && functionID != ast.InvalidNode && int(functionID) < len(functionDoc.Tree.Nodes) && functionDoc.Tree.Nodes[functionID].Kind == ast.KindFunctionExpr {
					definition := functionDoc.getDefForValue(functionID)
					if definition != ast.InvalidNode {
						defs = []GlobalSymbol{{URI: functionDoc.URI, NodeID: definition}}
						isCallMetamethod = true
					}
				}
			}
		}
	}

	var activeParam int

	for i := uint32(0); i < callNode.Count; i++ {
		if callNode.Extra+uint32(i) >= uint32(len(doc.Tree.ExtraList)) {
			continue
		}

		argID := doc.Tree.ExtraList[callNode.Extra+uint32(i)]
		if argID == ast.InvalidNode || int(argID) >= len(doc.Tree.Nodes) {
			continue
		}

		argNode := doc.Tree.Nodes[argID]

		if offset > argNode.End {
			activeParam = int(i) + 1
		} else {
			activeParam = int(i)

			break
		}
	}

	if trigger, ok := fiveMTriggerForCall(doc, callID); ok {
		if signatures := s.fiveMTriggerSignatures(doc, callID, trigger, funcName); len(signatures) > 0 {
			WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: SignatureHelp{Signatures: signatures, ActiveParameter: activeParam}})
			return
		}
	}

	var (
		signatures     []SignatureInformation
		bestSigIndex   int
		bestMatchScore = -1
	)

	for _, def := range defs {
		tDoc := s.Documents[def.URI]
		if tDoc == nil {
			continue
		}

		if int(def.NodeID) < len(tDoc.Tree.Nodes) {
			declaration := tDoc.Tree.Nodes[def.NodeID]
			if declaration.Start == declaration.End {
				var callable TypeSet
				if callNode.Kind == ast.KindMethodCall {
					callable = doc.inferMemberExpr(callNode)
					if len(callable.CallParams) > 0 && callable.CallParams[0].Name == "self" {
						callable.CallParams = callable.CallParams[1:]
						callable.CallSig = buildCallableSignature(callable.CallParams, callable.CallRet)
					}
				} else {
					callable = doc.InferType(callNode.Left)
				}
				if callable.CallSig != "" {
					signatures = append(signatures, buildSignatureInformationFromType(ctx.DisplayName, callable))
					continue
				}
			}
		}
		valID := tDoc.getAssignedValue(def.NodeID)
		if valID == ast.InvalidNode || int(valID) >= len(tDoc.Tree.Nodes) || tDoc.Tree.Nodes[valID].Kind != ast.KindFunctionExpr {
			continue
		}

		luadoc := *tDoc.GetLuaDoc(def.NodeID)
		funcNode := tDoc.Tree.Nodes[valID]

		hasMethodOverloads := len(luadoc.Overloads) > 0 && (callNode.Kind == ast.KindMethodCall || callNode.Kind == ast.KindCallExpr && getImplicitSelfOffset(ctx, callNode, tDoc, def.NodeID) < 0)
		if hasMethodOverloads {
			receiver := TypeSet{}
			if callNode.Kind == ast.KindMethodCall {
				receiver = doc.InferType(callNode.Left)
			} else if callee := doc.Tree.Nodes[callNode.Left]; callee.Kind == ast.KindMemberExpr && callee.Left != ast.InvalidNode {
				receiver = doc.InferType(callee.Left)
			}
			overloads, selected, score := signatureHelpFromMethodOverloads(s, doc, callNode, ctx.DisplayName, luadoc.Overloads, luadoc.Generics, receiver, callNode.Kind == ast.KindMethodCall)
			base := len(signatures)
			signatures = append(signatures, overloads...)
			if len(overloads) > 0 && score > bestMatchScore {
				bestSigIndex = base + selected
				bestMatchScore = score
			}
			continue
		}

		var (
			paramsInfo []ParameterInformation
			labels     []string
		)

		paramDocs := make(map[string]LuaDocParam)

		for _, p := range luadoc.Params {
			paramDocs[p.Name] = p
		}

		paramOffset := getImplicitSelfOffset(ctx, callNode, tDoc, def.NodeID)
		if isCallMetamethod {
			paramOffset = 1
		}

		if funcNode.Count > 0 {
			for i := uint32(0); i < funcNode.Count; i++ {
				if funcNode.Extra+uint32(i) >= uint32(len(tDoc.Tree.ExtraList)) {
					continue
				}

				pID := tDoc.Tree.ExtraList[funcNode.Extra+uint32(i)]
				if pID == ast.InvalidNode || int(pID) >= len(tDoc.Tree.Nodes) {
					continue
				}

				pNode := tDoc.Tree.Nodes[pID]
				if pNode.Start > pNode.End || pNode.End > uint32(len(tDoc.Source())) {
					continue
				}

				pName := ast.String(tDoc.Source()[pNode.Start:pNode.End])

				if i == 0 && paramOffset == 1 && (isCallMetamethod || pName == "self") {
					continue
				}

				label := pName

				var docContent *MarkupContent

				if pDoc, ok := paramDocs[pName]; ok {
					if pDoc.Type != "" {
						label += ": " + pDoc.Type
					}

					if pDoc.Desc != "" {
						docContent = new(MarkupContent{Kind: "markdown", Value: pDoc.Desc})
					}
				}

				labels = append(labels, label)

				paramsInfo = append(paramsInfo, ParameterInformation{
					Label:         label,
					Documentation: docContent,
				})
			}
		} else {
			for i, p := range luadoc.Params {
				if i == 0 && paramOffset == 1 && (isCallMetamethod || p.Name == "self") {
					continue
				}

				label := p.Name
				if p.Type != "" {
					label += ": " + p.Type
				}

				var docContent *MarkupContent

				if p.Desc != "" {
					docContent = new(MarkupContent{Kind: "markdown", Value: p.Desc})
				}

				labels = append(labels, label)

				paramsInfo = append(paramsInfo, ParameterInformation{
					Label:         label,
					Documentation: docContent,
				})
			}
		}

		var funcDoc *MarkupContent
		if nativeMeta, ok := fiveMNativeMetadataFor(tDoc, def.NodeID); ok {
			funcDoc = &MarkupContent{Kind: "markdown", Value: fiveMNativeDocumentation(nativeMeta, s.locale)}
		} else if luadoc.Description != "" {
			funcDoc = new(MarkupContent{Kind: "markdown", Value: s.stdlibDocumentation(tDoc, luadoc.Description)})
		}

		label := ctx.DisplayName + "(" + strings.Join(labels, ", ") + ")"
		if len(luadoc.Returns) > 0 {
			returnTypes := make([]string, 0, len(luadoc.Returns))
			for _, ret := range luadoc.Returns {
				returnTypes = append(returnTypes, ret.Type)
			}
			label += ": " + strings.Join(returnTypes, ", ")
		}

		signatures = append(signatures, SignatureInformation{
			Label:         label,
			Documentation: funcDoc,
			Parameters:    paramsInfo,
		})

		expectedArgs := max(int(funcNode.Count)-paramOffset, 0)

		var score int

		if expectedArgs == int(callNode.Count) {
			score = 2
		} else if expectedArgs > int(callNode.Count) {
			score = 1
		}

		if score > bestMatchScore {
			bestMatchScore = score
			bestSigIndex = len(signatures) - 1
		}

		// Function declarations can have overloads as well as methods. Keep
		// their declared signature and score the overloads against the written
		// arguments without synthesizing a method receiver.
		if len(luadoc.Overloads) > 0 && callNode.Kind == ast.KindCallExpr {
			overloads, selected, overloadScore := signatureHelpFromMethodOverloads(s, doc, callNode, ctx.DisplayName, luadoc.Overloads, luadoc.Generics, TypeSet{}, false)
			base := len(signatures)
			signatures = append(signatures, overloads...)
			if len(overloads) > 0 && overloadScore > bestMatchScore {
				bestSigIndex = base + selected
				bestMatchScore = overloadScore
			}
		}
	}

	if len(signatures) == 0 && callNode.Kind == ast.KindCallExpr {
		callable := doc.InferType(callNode.Left)
		seen := make(map[string]struct{})
		bestOverloadScore := -1
		queue := []string{callable.CustomName}
		for len(queue) > 0 {
			name := queue[0]
			queue = queue[1:]
			if name == "" {
				continue
			}
			if _, exists := seen[name]; exists {
				continue
			}
			seen[name] = struct{}{}
			entry := s.inferFirstGlobalSymbolEntry(doc, 0, ast.HashBytes([]byte(name)))
			if entry == nil {
				continue
			}
			if entry.LuaDoc != nil {
				for _, overload := range entry.LuaDoc.Overloads {
					parsed := ParseTypeString(overload)
					if parsed.IsCallable() {
						signatures = append(signatures, buildSignatureInformationFromType(ctx.DisplayName, parsed))
						score := -1
						paramCount := len(parsed.CallParams)
						variadic := paramCount > 0 && strings.TrimSpace(parsed.CallParams[paramCount-1].Name) == "..."
						fixedParamCount := paramCount
						if variadic {
							fixedParamCount--
						}
						argumentCount := int(callNode.Count)
						if variadic || argumentCount <= paramCount {
							omittedStart := min(argumentCount, fixedParamCount)
							score = 0
							if !variadic && argumentCount == paramCount {
								score = 2
							} else if !variadic {
								score = 1
							}
							for _, param := range parsed.CallParams[omittedStart:fixedParamCount] {
								if !strings.HasSuffix(strings.TrimSpace(param.Type), "?") {
									score = -1
									break
								}
							}
						}
						if score >= 0 {
							for i := 0; i < int(callNode.Count); i++ {
								if callNode.Extra+uint32(i) >= uint32(len(doc.Tree.ExtraList)) {
									score = -1
									break
								}
								argType := doc.InferType(doc.Tree.ExtraList[callNode.Extra+uint32(i)])
								paramIndex := i
								if variadic && paramIndex >= fixedParamCount {
									paramIndex = paramCount - 1
								}
								expected := ParseTypeString(parsed.CallParams[paramIndex].Type)
								if expected.Basics&TypeAny != 0 || argType.Basics == TypeUnknown && argType.CustomName == "" {
									continue
								}
								if expected.Basics&argType.Basics != 0 {
									score++
									continue
								}
								if expected.CustomName != "" {
									if !s.luaDocClassAssignable(doc, argType.CustomName, expected.CustomName) {
										score = -1
										break
									}
								} else if expected.Basics&argType.Basics == 0 {
									score = -1
									break
								}
								score++
							}
						}
						if score > bestOverloadScore {
							bestOverloadScore = score
							bestSigIndex = len(signatures) - 1
						}
					}
				}
			}
			queue = append(queue, symbolParents(entry)...)
		}
	}

	if len(signatures) == 0 {
		inferred := inferCallableTypeForSignature(doc, callNode, funcIdentID, ctx)

		if inferred.IsCallable() {
			signatures = append(signatures, buildSignatureInformationFromType(ctx.DisplayName, inferred))
			bestSigIndex = 0
		}
	}

	if len(signatures) == 0 {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	WriteMessage(s.Writer, Response{
		RPC: "2.0",
		ID:  req.ID,
		Result: SignatureHelp{
			Signatures:      signatures,
			ActiveSignature: bestSigIndex,
			ActiveParameter: activeParam,
		},
	})
}

func signatureHelpFromMethodOverloads(server *Server, doc *Document, call ast.Node, name string, overloadTypes []string, generics []LuaDocGeneric, receiver TypeSet, colonCall bool) ([]SignatureInformation, int, int) {
	signatures := make([]SignatureInformation, 0, len(overloadTypes))
	selected, bestScore := 0, -1
	genericBounds := make(map[string]string, len(generics))
	for _, generic := range generics {
		genericBounds[generic.Name] = generic.Parent
	}
	for _, overload := range overloadTypes {
		parsed := ParseTypeString(overload)
		if !parsed.IsCallable() {
			continue
		}
		params := slices.Clone(parsed.CallParams)
		if colonCall && len(params) > 0 && strings.TrimSpace(params[0].Name) == "self" {
			params = params[1:]
		} else if !colonCall && receiver.CustomName != "" && (len(params) == 0 || strings.TrimSpace(params[0].Name) != "self") {
			params = append([]LuaDocParam{{Name: "self", Type: receiver.CustomName}}, params...)
		}
		parsed.CallParams = params
		parsed.CallSig = buildCallableSignature(params, parsed.CallRet)
		signatures = append(signatures, buildSignatureInformationFromType(name, parsed))

		paramCount := len(params)
		variadic := paramCount > 0 && strings.TrimSpace(params[paramCount-1].Name) == "..."
		fixedParamCount := paramCount
		if variadic {
			fixedParamCount--
		}
		argumentCount := int(call.Count)
		score := -1
		if variadic || argumentCount <= paramCount {
			omittedStart := min(argumentCount, fixedParamCount)
			score = 0
			if !variadic && argumentCount == paramCount {
				score = 2
			} else if !variadic {
				score = 1
			}
			for _, param := range params[omittedStart:fixedParamCount] {
				if !strings.HasSuffix(strings.TrimSpace(param.Type), "?") {
					score = -1
					break
				}
			}
		}
		if score >= 0 {
			for i := 0; i < argumentCount; i++ {
				if call.Extra+uint32(i) >= uint32(len(doc.Tree.ExtraList)) {
					score = -1
					break
				}
				argType := doc.InferType(doc.Tree.ExtraList[call.Extra+uint32(i)])
				paramIndex := i
				if variadic && paramIndex >= fixedParamCount {
					paramIndex = paramCount - 1
				}
				expected := ParseTypeString(params[paramIndex].Type)
				if expected.Basics&TypeAny != 0 || argType.Basics == TypeUnknown && argType.CustomName == "" {
					continue
				}
				if bound, generic := genericBounds[expected.CustomName]; generic && expected.CustomName != "" {
					// A generic parameter accepts a concrete argument here. Keep it
					// neutral so a matching concrete overload can still rank higher.
					if bound != "" && (server == nil || !server.luaDocClassAssignable(doc, argType.CustomName, bound)) {
						score = -1
						break
					}
					continue
				}
				if expected.Basics&argType.Basics != 0 {
					score++
					continue
				}
				if expected.CustomName != "" {
					if server == nil || !server.luaDocClassAssignable(doc, argType.CustomName, expected.CustomName) {
						score = -1
						break
					}
				} else if expected.Basics&argType.Basics == 0 {
					score = -1
					break
				}
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			selected = len(signatures) - 1
		}
	}
	return signatures, selected, bestScore
}

func buildCallableHoverText(name string, inferred TypeSet, locale string) string {
	var b strings.Builder

	if inferred.IsCallableProxy() {
		b.WriteString(localization.Message(locale, "hover.callable-proxy"))
	} else {
		b.WriteString(localization.Message(locale, "hover.callable"))
	}

	b.WriteString("```lua\n")
	b.WriteString(buildCallableLabel(name, inferred))
	b.WriteString("\n```")

	return b.String()
}

func buildCallableLabel(name string, inferred TypeSet) string {
	if len(inferred.CallParams) == 0 {
		if inferred.CallSig != "" {
			if after, ok := strings.CutPrefix(inferred.CallSig, "fun"); ok {
				return name + after
			}
			return inferred.CallSig
		}

		return name + "()"
	}

	params := make([]string, 0, len(inferred.CallParams))
	for _, param := range inferred.CallParams {
		label := param.Name
		if param.Type != "" {
			if label != "" {
				label += ": "
			}
			label += param.Type
		}
		params = append(params, label)
	}

	label := name + "(" + strings.Join(params, ", ") + ")"
	if len(inferred.CallRet) == 1 && inferred.CallRet[0].Type != "" {
		label += ": " + inferred.CallRet[0].Type
	}

	return label
}

func buildSignatureInformationFromType(name string, inferred TypeSet) SignatureInformation {
	paramsInfo := make([]ParameterInformation, 0, len(inferred.CallParams))
	for _, param := range inferred.CallParams {
		label := param.Name
		if param.Type != "" {
			if label != "" {
				label += ": "
			}
			label += param.Type
		}

		var docContent *MarkupContent
		if param.Desc != "" {
			docContent = &MarkupContent{Kind: "markdown", Value: param.Desc}
		}

		paramsInfo = append(paramsInfo, ParameterInformation{Label: label, Documentation: docContent})
	}

	return SignatureInformation{
		Label:      buildCallableLabel(name, inferred),
		Parameters: paramsInfo,
	}
}

func inferCallableTypeForSignature(doc *Document, callNode ast.Node, funcIdentID ast.NodeID, ctx *SymbolContext) TypeSet {
	if ctx != nil && ctx.TargetDefID != ast.InvalidNode && ctx.TargetDoc != nil {
		if inferred := ctx.TargetDoc.InferType(ctx.TargetDefID); inferred.IsCallable() {
			return inferred
		}
	}

	if inferred := doc.InferType(funcIdentID); inferred.IsCallable() {
		return inferred
	}

	if ctx != nil && ctx.TargetDoc != nil && ctx.TargetDefID != ast.InvalidNode {
		if valID := ctx.TargetDoc.getAssignedValue(ctx.TargetDefID); valID != ast.InvalidNode && int(valID) < len(ctx.TargetDoc.Tree.Nodes) {
			if ctx.TargetDoc.Tree.Nodes[valID].Kind == ast.KindMemberExpr {
				member := ctx.TargetDoc.Tree.Nodes[valID]
				if proxyCtx := doc.Server.resolveSymbolNode(ctx.TargetDoc.URI, ctx.TargetDoc, member.Right); proxyCtx != nil && proxyCtx.TargetDoc != nil && proxyCtx.TargetDefID != ast.InvalidNode && proxyCtx.FiveMExportRes != "" {
					return proxyCtx.TargetDoc.makeCallableProxyType(proxyCtx.TargetDefID)
				}
			}
		}
	}

	if doc.Server != nil && callNode.Kind == ast.KindMethodCall {
		if exportRes := doc.Server.getFiveMExportResource(doc, callNode.Left); exportRes != "" {
			if proxyCtx := doc.Server.resolveSymbolNode(doc.URI, doc, callNode.Right); proxyCtx != nil && proxyCtx.TargetDoc != nil && proxyCtx.TargetDefID != ast.InvalidNode {
				return proxyCtx.TargetDoc.makeCallableProxyType(proxyCtx.TargetDefID)
			}
		}
	}

	return TypeSet{}
}

func (s *Server) handleInlayHint(req Request) {
	var params InlayHintParams

	err := json.Unmarshal(req.Params, &params)
	if err != nil {
		return
	}

	if !s.InlayParamHints && !s.InlayImplicitSelf {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: []InlayHint{}})

		return
	}

	uri := s.normalizeURI(params.TextDocument.URI)

	doc, ok := s.Documents[uri]
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: []InlayHint{}})

		return
	}

	startOffset := doc.Tree.Offset(params.Range.Start.Line, params.Range.Start.Character)
	endOffset := doc.Tree.Offset(params.Range.End.Line, params.Range.End.Character)

	var hints []InlayHint

	for i := 1; i < len(doc.Tree.Nodes); i++ {
		node := doc.Tree.Nodes[i]

		if node.Start > endOffset || node.End < startOffset {
			continue
		}

		// 1. Implicit 'self' hint for method definitions
		if s.InlayImplicitSelf && node.Kind == ast.KindFunctionStmt {
			if int(node.Left) < len(doc.Tree.Nodes) && doc.Tree.Nodes[node.Left].Kind == ast.KindMethodName {
				nameNode := doc.Tree.Nodes[node.Left]

				var funcNode ast.Node

				if int(node.Right) < len(doc.Tree.Nodes) {
					funcNode = doc.Tree.Nodes[node.Right]
				}

				var parenOff uint32

				if nameNode.End != 0xFFFFFFFF && nameNode.End <= uint32(len(doc.Source())) {
					for j := nameNode.End; j < uint32(len(doc.Source())); j++ {
						if doc.Source()[j] == '(' {
							parenOff = j + 1

							break
						}
					}
				}

				if parenOff > 0 {
					var label string

					if funcNode.Count > 0 {
						label = "self, "
					} else {
						label = "self"
					}

					sLine, sCol := doc.Tree.Position(parenOff)

					hints = append(hints, InlayHint{
						Position: Position{Line: sLine, Character: sCol},
						Label:    label,
						Kind:     ParameterHint,
						Tooltip:  s.message("inlay.self"),
					})
				}
			}

			continue
		}

		// 2. Parameter name hints for function calls
		if !s.InlayParamHints {
			continue
		}

		if node.Kind != ast.KindCallExpr && node.Kind != ast.KindMethodCall {
			continue
		}

		if node.Count == 0 {
			continue
		}

		var funcIdentID ast.NodeID

		if node.Kind == ast.KindMethodCall {
			funcIdentID = node.Right
		} else {
			funcIdentID = node.Left
			if int(funcIdentID) < len(doc.Tree.Nodes) && doc.Tree.Nodes[funcIdentID].Kind == ast.KindMemberExpr {
				funcIdentID = doc.Tree.Nodes[funcIdentID].Right
			}
		}

		if int(funcIdentID) >= len(doc.Tree.Nodes) || doc.Tree.Nodes[funcIdentID].Kind != ast.KindIdent {
			continue
		}

		ctx := s.resolveSymbolAt(uri, doc.Tree.Nodes[funcIdentID].Start)
		if ctx == nil || ctx.TargetDoc == nil || ctx.TargetDefID == ast.InvalidNode {
			continue
		}

		valID := ctx.TargetDoc.getAssignedValue(ctx.TargetDefID)
		if valID == ast.InvalidNode || int(valID) >= len(ctx.TargetDoc.Tree.Nodes) || ctx.TargetDoc.Tree.Nodes[valID].Kind != ast.KindFunctionExpr {
			continue
		}

		paramOffset := getImplicitSelfOffset(ctx, node, ctx.TargetDoc, ctx.TargetDefID)

		funcNode := ctx.TargetDoc.Tree.Nodes[valID]

		for j := uint32(0); j < node.Count; j++ {
			paramIdx := int(j) + paramOffset

			if paramIdx < 0 || paramIdx >= int(funcNode.Count) {
				continue
			}

			// SAFE GUARD: ExtraList and Node indexing for arguments
			if node.Extra+uint32(j) >= uint32(len(doc.Tree.ExtraList)) {
				continue
			}

			argID := doc.Tree.ExtraList[node.Extra+uint32(j)]
			if argID == ast.InvalidNode || int(argID) >= len(doc.Tree.Nodes) {
				continue
			}

			argNode := doc.Tree.Nodes[argID]

			if funcNode.Extra+uint32(paramIdx) >= uint32(len(ctx.TargetDoc.Tree.ExtraList)) {
				continue
			}

			pID := ctx.TargetDoc.Tree.ExtraList[funcNode.Extra+uint32(paramIdx)]
			if pID == ast.InvalidNode || int(pID) >= len(ctx.TargetDoc.Tree.Nodes) {
				continue
			}

			pNode := ctx.TargetDoc.Tree.Nodes[pID]
			if pNode.Kind == ast.KindVararg {
				continue
			}

			if pNode.Start > pNode.End || pNode.End > uint32(len(ctx.TargetDoc.Source())) {
				continue
			}

			pName := ctx.TargetDoc.Source()[pNode.Start:pNode.End]

			if bytes.Equal(pName, []byte("self")) {
				continue
			}

			if s.InlaySuppressMatch && argNode.Kind == ast.KindIdent {
				if argNode.Start <= argNode.End && argNode.End <= uint32(len(doc.Source())) {
					argName := doc.Source()[argNode.Start:argNode.End]
					if bytes.Equal(pName, argName) {
						continue
					}
				}
			}

			if argNode.Start == 0xFFFFFFFF {
				continue
			}

			sLine, sCol := doc.Tree.Position(argNode.Start)
			hints = append(hints, InlayHint{
				Position:     Position{Line: sLine, Character: sCol},
				Label:        ast.String(pName) + ":",
				Kind:         ParameterHint,
				PaddingRight: true,
			})
		}
	}

	if hints == nil {
		hints = []InlayHint{}
	}

	WriteMessage(s.Writer, Response{
		RPC:    "2.0",
		ID:     req.ID,
		Result: hints,
	})
}

// handleInlayHintResolve resolves additional information for an inlay hint
// that was deferred during the initial request. Currently pass-through;
// future: resolve tooltips lazily for expensive type computations.
func (s *Server) handleInlayHintResolve(req Request) {
	var hint InlayHint

	if err := json.Unmarshal(req.Params, &hint); err != nil {
		return
	}

	// Future: if hint.Data contains context info, resolve tooltip from type info.
	WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: hint})
}

func (s *Server) handleDocumentHighlight(req Request) {
	var params DocumentHighlightParams

	err := json.Unmarshal(req.Params, &params)
	if err != nil {
		return
	}

	if !s.FeatureDocHighlight {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	uri := s.normalizeURI(params.TextDocument.URI)

	doc, ok := s.Documents[uri]
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	offset := doc.Tree.Offset(params.Position.Line, params.Position.Character)

	ctx := s.resolveSymbolAt(uri, offset)
	if ctx == nil {
		curr := doc.Tree.NodeAt(offset)

		for curr != ast.InvalidNode {
			node := doc.Tree.Nodes[curr]

			if node.Kind == ast.KindCallExpr || node.Kind == ast.KindMethodCall {
				var funcIdentID ast.NodeID

				if node.Kind == ast.KindMethodCall {
					funcIdentID = node.Right
				} else {
					funcIdentID = node.Left
					if doc.Tree.Nodes[funcIdentID].Kind == ast.KindMemberExpr {
						funcIdentID = doc.Tree.Nodes[funcIdentID].Right
					}
				}

				if funcIdentID != ast.InvalidNode && doc.Tree.Nodes[funcIdentID].Kind == ast.KindIdent {
					ctx = s.resolveSymbolNode(uri, doc, funcIdentID)
				}

				break
			}

			curr = node.Parent
		}
	}

	if ctx == nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: []DocumentHighlight{}})

		return
	}

	highlights := s.getDocumentHighlights(uri, doc, ctx)

	WriteMessage(s.Writer, Response{
		RPC:    "2.0",
		ID:     req.ID,
		Result: highlights,
	})
}

// handleSemanticTokensFull emits token positions in the client's negotiated encoding.
func (s *Server) handleSemanticTokensFull(req Request) {
	var params SemanticTokensParams

	err := json.Unmarshal(req.Params, &params)
	if err != nil {
		return
	}

	uri := s.normalizeURI(params.TextDocument.URI)

	doc, ok := s.Documents[uri]
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	s.semTokensBuf = s.semTokensBuf[:0]

	for i := 1; i < len(doc.Tree.Nodes); i++ {
		node := doc.Tree.Nodes[i]

		var (
			tokenType uint32 = 0xFFFFFFFF
			modifiers uint32 = 0
		)

		switch node.Kind {
		case ast.KindNumber:
			tokenType = 6
		case ast.KindString:
			tokenType = 7
		case ast.KindHashedString:
			tokenType = 9
		case ast.KindTrue, ast.KindFalse, ast.KindNil:
			tokenType = 8
		case ast.KindIdent:
			tokenType = 0

			identBytes := doc.Source()[node.Start:node.End]

			defID := doc.referenceAt(ast.NodeID(i))
			isDecl := ast.NodeID(i) == defID

			if isDecl {
				modifiers |= 1 << 0 // declaration
			}

			if defID == ast.InvalidNode {

				if s.isKnownGlobal(doc, identBytes) || (bytes.Equal(identBytes, []byte("source")) && s.isFiveMServerEventSourceReference(doc, ast.NodeID(i))) {
					modifiers |= 1 << 3 // defaultLibrary
				}
			} else {
				pNode := doc.Tree.Nodes[defID]
				if pNode.Parent != ast.InvalidNode {
					parentOfDef := doc.Tree.Nodes[pNode.Parent]
					if parentOfDef.Kind == ast.KindFunctionExpr || parentOfDef.Kind == ast.KindFunctionStmt {
						if parentOfDef.Left != defID && parentOfDef.Right != defID {
							tokenType = 2 // parameter
						}
					}
				}

				if ast.Attr(doc.Tree.Nodes[defID].Extra) != ast.AttrNone {
					parentOfDef := doc.Tree.Nodes[doc.Tree.Nodes[defID].Parent]
					if parentOfDef.Kind == ast.KindNameList {
						modifiers |= 1 << 1 // readonly
					}
				}
			}

			parentID := node.Parent
			if parentID != ast.InvalidNode {
				pNode := doc.Tree.Nodes[parentID]

				if pNode.Kind == ast.KindMemberExpr && pNode.Right == ast.NodeID(i) {
					tokenType = 1 // property
				} else if pNode.Kind == ast.KindMethodCall && pNode.Right == ast.NodeID(i) {
					tokenType = 4 // method
				} else if pNode.Kind == ast.KindMethodName && pNode.Right == ast.NodeID(i) {
					tokenType = 4 // method
				} else if pNode.Kind == ast.KindRecordField && pNode.Left == ast.NodeID(i) {
					tokenType = 1 // property
				}
			}

			if tokenType == 0 || tokenType == 1 {
				targetDoc := doc
				targetDef := defID

				if defID == ast.InvalidNode {
					hash := ast.HashBytes(identBytes)
					recHash := uint64(0)
					identName := ast.String(identBytes)

					if tokenType == 1 && parentID != ast.InvalidNode {
						pNode := doc.Tree.Nodes[parentID]
						recID := pNode.Left
						recBytes := doc.Source()[doc.Tree.Nodes[recID].Start:doc.Tree.Nodes[recID].End]
						recHash = ast.HashBytes(recBytes)
					}

					if syms, ok := s.getGlobalSymbols(doc, recHash, hash); ok && len(syms) > 0 {
						sym := syms[0]
						if gDoc, ok := s.Documents[sym.URI]; ok {
							targetDoc = gDoc
							targetDef = sym.NodeID
						}
					} else if tokenType == 1 && parentID != ast.InvalidNode {
						if resObj, _ := s.resolveFiveMExportResource(doc, doc.Tree.Nodes[parentID].Left); resObj != nil {
							defs, isExported := s.getFiveMResourceExportDefinitions(resObj, identName)
							if isExported && len(defs) > 0 {
								if gDoc, ok := s.Documents[defs[0].URI]; ok {
									targetDoc = gDoc
									targetDef = defs[0].NodeID
								}
							}
						}
					}
				}

				if targetDef != ast.InvalidNode {
					valID := targetDoc.getAssignedValue(targetDef)
					if valID != ast.InvalidNode {
						vNode := targetDoc.Tree.Nodes[valID]
						switch vNode.Kind {
						case ast.KindFunctionExpr:
							if tokenType == 1 {
								tokenType = 4 // method
							} else {
								tokenType = 3 // function
							}
						case ast.KindTableExpr:
							tokenType = 5 // class
						}
					} else {
						parentID := targetDoc.Tree.Nodes[targetDef].Parent
						if parentID != ast.InvalidNode {
							parentNode := targetDoc.Tree.Nodes[parentID]
							if parentNode.Kind == ast.KindFunctionStmt || parentNode.Kind == ast.KindLocalFunction {
								if tokenType == 1 {
									tokenType = 4 // method
								} else {
									tokenType = 3 // function
								}
							}
						}
					}
				}
			}

			if defID != ast.InvalidNode {
				isDep, _ := doc.HasDeprecatedTag(defID)
				if isDep {
					modifiers |= 1 << 2 // deprecated
				}
			}
		}

		if tokenType == 0xFFFFFFFF {
			continue
		}

		s.semTokensBuf = append(s.semTokensBuf, SemanticToken{
			Start:     node.Start,
			End:       node.End,
			TokenType: tokenType,
			Modifiers: modifiers,
		})
	}

	slices.SortFunc(s.semTokensBuf, func(a, b SemanticToken) int {
		return cmp.Compare(a.Start, b.Start)
	})

	// Reserve the encoded size in one step. Incremental append growth can round
	// an ordinary buffer just over maxReusableBufferCapacity, causing the request
	// cleanup to discard it and repeat the allocation on the next request.
	if required := len(s.semTokensBuf) * 5; cap(s.semDataBuf) < required {
		s.semDataBuf = make([]uint32, 0, required)
	}
	s.semDataBuf = s.semDataBuf[:0]

	var (
		prevLine uint32
		prevCol  uint32
		lineIdx  uint32
		lineByte uint32
		lineCol  uint32
	)

	lineOffsets := doc.Tree.LineOffsets
	numLines := uint32(len(lineOffsets))

	for _, t := range s.semTokensBuf {
		for lineIdx+1 < numLines && lineOffsets[lineIdx+1] <= t.Start {
			lineIdx++
			lineByte = lineOffsets[lineIdx]
			lineCol = 0
		}

		line := lineIdx
		col := t.Start - lineOffsets[lineIdx]
		length := t.End - t.Start
		if s.positionEncoding != "utf-8" {
			source := doc.Source()
			for lineByte < t.Start {
				r, size := utf8.DecodeRune(source[lineByte:t.Start])
				if r > 0xFFFF && s.positionEncoding == "utf-16" {
					lineCol += 2
				} else {
					lineCol++
				}
				lineByte += uint32(size)
			}
			col = lineCol
			length = 0
			for byteOffset := t.Start; byteOffset < t.End; {
				r, size := utf8.DecodeRune(source[byteOffset:t.End])
				if r > 0xFFFF && s.positionEncoding == "utf-16" {
					length += 2
				} else {
					length++
				}
				byteOffset += uint32(size)
			}
		}

		deltaLine := line - prevLine
		deltaCol := col

		if deltaLine == 0 {
			deltaCol = col - prevCol
		}

		s.semDataBuf = append(s.semDataBuf, deltaLine, deltaCol, length, t.TokenType, t.Modifiers)

		prevLine = line
		prevCol = col
	}

	WriteMessage(s.Writer, Response{
		RPC: "2.0",
		ID:  req.ID,
		Result: SemanticTokens{
			Data: s.semDataBuf,
		},
	})
}

// handleSemanticTokensRange emits negotiated-encoding positions scoped to a range.
func (s *Server) handleSemanticTokensRange(req Request) {
	var params SemanticTokensRangeParams

	if err := json.Unmarshal(req.Params, &params); err != nil {
		return
	}

	uri := s.normalizeURI(params.TextDocument.URI)

	doc, ok := s.Documents[uri]
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	rangeStart := doc.Tree.Offset(params.Range.Start.Line, params.Range.Start.Character)
	rangeEnd := doc.Tree.Offset(params.Range.End.Line, params.Range.End.Character)

	s.semTokensBuf = s.semTokensBuf[:0]

	for i := 1; i < len(doc.Tree.Nodes); i++ {
		node := doc.Tree.Nodes[i]

		// Skip nodes entirely outside the requested range.
		if node.End <= rangeStart || node.Start >= rangeEnd {
			continue
		}

		var (
			tokenType uint32 = 0xFFFFFFFF
			modifiers uint32 = 0
		)

		switch node.Kind {
		case ast.KindNumber:
			tokenType = 6
		case ast.KindString:
			tokenType = 7
		case ast.KindHashedString:
			tokenType = 9
		case ast.KindTrue, ast.KindFalse, ast.KindNil:
			tokenType = 8
		case ast.KindIdent:
			tokenType = 0

			identBytes := doc.Source()[node.Start:node.End]

			defID := doc.referenceAt(ast.NodeID(i))
			isDecl := ast.NodeID(i) == defID

			if isDecl {
				modifiers |= 1 << 0 // declaration
			}

			if defID == ast.InvalidNode {

				if s.isKnownGlobal(doc, identBytes) || (bytes.Equal(identBytes, []byte("source")) && s.isFiveMServerEventSourceReference(doc, ast.NodeID(i))) {
					modifiers |= 1 << 3 // defaultLibrary
				}
			} else {
				pNode := doc.Tree.Nodes[defID]
				if pNode.Parent != ast.InvalidNode {
					parentOfDef := doc.Tree.Nodes[pNode.Parent]
					if parentOfDef.Kind == ast.KindFunctionExpr || parentOfDef.Kind == ast.KindFunctionStmt {
						if parentOfDef.Left != defID && parentOfDef.Right != defID {
							tokenType = 2 // parameter
						}
					}
				}

				if ast.Attr(doc.Tree.Nodes[defID].Extra) != ast.AttrNone {
					parentOfDef := doc.Tree.Nodes[doc.Tree.Nodes[defID].Parent]
					if parentOfDef.Kind == ast.KindNameList {
						modifiers |= 1 << 1 // readonly
					}
				}
			}

			parentID := node.Parent
			if parentID != ast.InvalidNode {
				pNode := doc.Tree.Nodes[parentID]

				if pNode.Kind == ast.KindMemberExpr && pNode.Right == ast.NodeID(i) {
					tokenType = 1 // property
				} else if pNode.Kind == ast.KindMethodCall && pNode.Right == ast.NodeID(i) {
					tokenType = 4 // method
				} else if pNode.Kind == ast.KindMethodName && pNode.Right == ast.NodeID(i) {
					tokenType = 4 // method
				} else if pNode.Kind == ast.KindRecordField && pNode.Left == ast.NodeID(i) {
					tokenType = 1 // property
				}
			}

			if tokenType == 0 || tokenType == 1 {
				targetDoc := doc
				targetDef := defID

				if defID == ast.InvalidNode {
					hash := ast.HashBytes(identBytes)
					recHash := uint64(0)
					identName := ast.String(identBytes)

					if tokenType == 1 && parentID != ast.InvalidNode {
						pNode := doc.Tree.Nodes[parentID]
						recID := pNode.Left
						recBytes := doc.Source()[doc.Tree.Nodes[recID].Start:doc.Tree.Nodes[recID].End]
						recHash = ast.HashBytes(recBytes)
					}

					if syms, ok := s.getGlobalSymbols(doc, recHash, hash); ok && len(syms) > 0 {
						sym := syms[0]
						if gDoc, ok := s.Documents[sym.URI]; ok {
							targetDoc = gDoc
							targetDef = sym.NodeID
						}
					} else if tokenType == 1 && parentID != ast.InvalidNode {
						if resObj, _ := s.resolveFiveMExportResource(doc, doc.Tree.Nodes[parentID].Left); resObj != nil {
							defs, isExported := s.getFiveMResourceExportDefinitions(resObj, identName)
							if isExported && len(defs) > 0 {
								if gDoc, ok := s.Documents[defs[0].URI]; ok {
									targetDoc = gDoc
									targetDef = defs[0].NodeID
								}
							}
						}
					}
				}

				if targetDef != ast.InvalidNode {
					valID := targetDoc.getAssignedValue(targetDef)
					if valID != ast.InvalidNode {
						vNode := targetDoc.Tree.Nodes[valID]
						switch vNode.Kind {
						case ast.KindFunctionExpr:
							if tokenType == 1 {
								tokenType = 4 // method
							} else {
								tokenType = 3 // function
							}
						case ast.KindTableExpr:
							tokenType = 5 // class
						}
					} else {
						parentID := targetDoc.Tree.Nodes[targetDef].Parent
						if parentID != ast.InvalidNode {
							parentNode := targetDoc.Tree.Nodes[parentID]
							if parentNode.Kind == ast.KindFunctionStmt || parentNode.Kind == ast.KindLocalFunction {
								if tokenType == 1 {
									tokenType = 4 // method
								} else {
									tokenType = 3 // function
								}
							}
						}
					}
				}
			}

			if defID != ast.InvalidNode {
				isDep, _ := doc.HasDeprecatedTag(defID)
				if isDep {
					modifiers |= 1 << 2 // deprecated
				}
			}
		}

		if tokenType == 0xFFFFFFFF {
			continue
		}

		s.semTokensBuf = append(s.semTokensBuf, SemanticToken{
			Start:     node.Start,
			End:       node.End,
			TokenType: tokenType,
			Modifiers: modifiers,
		})
	}

	slices.SortFunc(s.semTokensBuf, func(a, b SemanticToken) int {
		return cmp.Compare(a.Start, b.Start)
	})

	s.semDataBuf = s.semDataBuf[:0]

	var (
		prevLine uint32
		prevCol  uint32
		lineIdx  uint32
		lineByte uint32
		lineCol  uint32
	)

	lineOffsets := doc.Tree.LineOffsets
	numLines := uint32(len(lineOffsets))

	for _, t := range s.semTokensBuf {
		for lineIdx+1 < numLines && lineOffsets[lineIdx+1] <= t.Start {
			lineIdx++
			lineByte = lineOffsets[lineIdx]
			lineCol = 0
		}

		line := lineIdx
		col := t.Start - lineOffsets[lineIdx]
		length := t.End - t.Start
		if s.positionEncoding != "utf-8" {
			source := doc.Source()
			for lineByte < t.Start {
				r, size := utf8.DecodeRune(source[lineByte:t.Start])
				if r > 0xFFFF && s.positionEncoding == "utf-16" {
					lineCol += 2
				} else {
					lineCol++
				}
				lineByte += uint32(size)
			}
			col = lineCol
			length = 0
			for byteOffset := t.Start; byteOffset < t.End; {
				r, size := utf8.DecodeRune(source[byteOffset:t.End])
				if r > 0xFFFF && s.positionEncoding == "utf-16" {
					length += 2
				} else {
					length++
				}
				byteOffset += uint32(size)
			}
		}

		deltaLine := line - prevLine
		deltaCol := col

		if deltaLine == 0 {
			deltaCol = col - prevCol
		}

		s.semDataBuf = append(s.semDataBuf, deltaLine, deltaCol, length, t.TokenType, t.Modifiers)

		prevLine = line
		prevCol = col
	}

	WriteMessage(s.Writer, Response{
		RPC: "2.0",
		ID:  req.ID,
		Result: SemanticTokens{
			Data: s.semDataBuf,
		},
	})
}

func (s *Server) handleSelectionRange(req Request) {
	var params SelectionRangeParams

	err := json.Unmarshal(req.Params, &params)
	if err != nil {
		return
	}

	uri := s.normalizeURI(params.TextDocument.URI)

	doc, ok := s.Documents[uri]
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	var ranges []SelectionRange

	for _, pos := range params.Positions {
		offset := doc.Tree.Offset(pos.Line, pos.Character)
		currID := doc.Tree.NodeAt(offset)

		var (
			first *SelectionRange
			curr  *SelectionRange
		)

		for currID != ast.InvalidNode {
			node := doc.Tree.Nodes[currID]

			sr := new(SelectionRange{
				Range: getRange(doc.Tree, node.Start, node.End),
			})

			if first == nil {
				first = sr
				curr = sr
			} else {
				// Skip duplicate ranges to make the selection expansion feel natural
				if curr.Range != sr.Range {
					curr.Parent = sr
					curr = sr
				}
			}

			currID = node.Parent
		}

		if first != nil {
			ranges = append(ranges, *first)
		} else {
			ranges = append(ranges, SelectionRange{
				Range: Range{Start: pos, End: pos},
			})
		}
	}

	if ranges == nil {
		ranges = []SelectionRange{}
	}

	WriteMessage(s.Writer, Response{
		RPC:    "2.0",
		ID:     req.ID,
		Result: ranges,
	})
}

func (s *Server) handleFoldingRange(req Request) {
	var params FoldingRangeParams

	err := json.Unmarshal(req.Params, &params)
	if err != nil {
		return
	}

	uri := s.normalizeURI(params.TextDocument.URI)

	doc, ok := s.Documents[uri]
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	ranges := make([]FoldingRange, 0, 64)

	for i := 1; i < len(doc.Tree.Nodes); i++ {
		node := doc.Tree.Nodes[i]

		switch node.Kind {
		case ast.KindFunctionExpr, ast.KindTableExpr, ast.KindDo, ast.KindWhile, ast.KindRepeat, ast.KindIf, ast.KindElseIf, ast.KindElse, ast.KindForNum, ast.KindForIn, ast.KindString:
			sLine, sCol := doc.Tree.Position(node.Start)
			eLine, eCol := doc.Tree.Position(node.End)

			// Only fold if it spans multiple lines
			if sLine < eLine {
				ranges = append(ranges, FoldingRange{
					StartLine:      sLine,
					StartCharacter: sCol,
					EndLine:        eLine,
					EndCharacter:   eCol,
				})
			}
		}
	}

	for _, c := range doc.Tree.Comments {
		sLine, sCol := doc.Tree.Position(c.Start)
		eLine, eCol := doc.Tree.Position(c.End)

		if sLine < eLine {
			ranges = append(ranges, FoldingRange{
				StartLine:      sLine,
				StartCharacter: sCol,
				EndLine:        eLine,
				EndCharacter:   eCol,
				Kind:           "comment",
			})
		}
	}

	WriteMessage(s.Writer, Response{
		RPC:    "2.0",
		ID:     req.ID,
		Result: ranges,
	})
}

func (s *Server) handleCodeLens(req Request) {
	if !s.FeatureCodeLens {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	var params CodeLensParams

	err := json.Unmarshal(req.Params, &params)
	if err != nil {
		return
	}

	uri := s.normalizeURI(params.TextDocument.URI)

	doc, ok := s.Documents[uri]
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	var lenses []CodeLens

	for i := 1; i < len(doc.Tree.Nodes); i++ {
		node := doc.Tree.Nodes[i]

		if node.Kind == ast.KindLocalFunction || node.Kind == ast.KindFunctionStmt {
			identNodeID := node.Left

			for {
				if identNodeID == ast.InvalidNode || int(identNodeID) >= len(doc.Tree.Nodes) {
					break
				}

				n := doc.Tree.Nodes[identNodeID]

				if n.Kind == ast.KindMethodName || n.Kind == ast.KindMemberExpr {
					identNodeID = n.Right
				} else {
					break
				}
			}

			if identNodeID == ast.InvalidNode || int(identNodeID) >= len(doc.Tree.Nodes) || doc.Tree.Nodes[identNodeID].Kind != ast.KindIdent {
				continue
			}

			lenses = append(lenses, CodeLens{
				Range: getNodeRange(doc.Tree, identNodeID),
				Data: map[string]any{
					"uri":    uri,
					"nodeId": float64(identNodeID),
				},
			})
		}
	}

	if lenses == nil {
		lenses = []CodeLens{}
	}

	// Add CodeLens entries for FiveM events (AddHandler and RegisterNetEvent)
	for _, ev := range doc.FiveMEvents {
		if ev.Kind != FiveMEventAddHandler && ev.Kind != FiveMEventRegisterNet {
			continue
		}
		if ev.NodeID == ast.InvalidNode {
			continue
		}
		// Anchor position for CodeLens above the event node
		eventRange := getNodeRange(doc.Tree, ev.NodeID)
		start, _ := doc.fiveMEventNameOffsets(ev.NodeID)
		locations := s.getFiveMEventReferenceLocations(doc, start)
		count := len(locations)
		if count == 0 {
			continue
		}
		lens := CodeLens{
			Range: eventRange,
			Data: map[string]any{
				"uri":    uri,
				"nodeId": float64(ev.NodeID),
			},
		}
		lenses = append(lenses, lens)
	}

	WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: lenses})
}

func (s *Server) handleCodeLensResolve(req Request) {
	var codeLens CodeLens

	err := json.Unmarshal(req.Params, &codeLens)
	if err != nil {
		return
	}

	data, ok := codeLens.Data.(map[string]any)
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: codeLens})

		return
	}

	uri, _ := data["uri"].(string)
	nodeIDFloat, _ := data["nodeId"].(float64)
	nodeID := ast.NodeID(nodeIDFloat)

	doc, ok := s.Documents[uri]
	if !ok || nodeID == ast.InvalidNode || int(nodeID) >= len(doc.Tree.Nodes) {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: codeLens})

		return
	}

	identNode := doc.Tree.Nodes[nodeID]

	var locations []Location
	if eventStart, _ := doc.fiveMEventNameOffsets(nodeID); eventStart != 0 {
		if eventLocations := s.getFiveMEventReferenceLocations(doc, eventStart); len(eventLocations) > 0 {
			locations = eventLocations
		}
	}
	if len(locations) == 0 {
		ctx := s.resolveSymbolAt(uri, identNode.Start)
		if ctx == nil {
			codeLens.Command = nil

			WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: codeLens})

			return
		}

		locations = s.getReferences(ctx, false)
	}

	// CodeLens shows reference count as informational only.
	// Clients use standard textDocument/references for navigation.
	codeLens.Command = nil

	WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: codeLens})
}

// handleDocumentLink returns links for require(), dofile(), and loadfile() calls.
func (s *Server) handleDocumentLink(req Request) {
	var params DocumentLinkParams

	if err := json.Unmarshal(req.Params, &params); err != nil {
		return
	}

	uri := s.normalizeURI(params.TextDocument.URI)

	doc, ok := s.Documents[uri]
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	if doc.Tree == nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	var links []DocumentLink
	if doc.IsFiveMManifest {
		if res := s.parseFiveMManifest(doc); res != nil && res.Manifest != nil {
			for _, entry := range res.Manifest.Entries {
				target := s.manifestPathTarget(doc, entry)
				if target != "" {
					links = append(links, DocumentLink{Range: entry.ValueRange, Target: target, Tooltip: fmt.Sprintf(s.message("link.open"), entry.Value)})
				}
			}
		}
	}

	for id := range doc.Tree.Nodes {
		node := &doc.Tree.Nodes[id]
		if node.Kind != ast.KindCallExpr {
			continue
		}

		funcNode := &doc.Tree.Nodes[node.Left]
		if funcNode.Kind != ast.KindIdent {
			continue
		}

		funcName := doc.Source()[funcNode.Start:funcNode.End]
		if !bytes.Equal(funcName, []byte("require")) &&
			!bytes.Equal(funcName, []byte("dofile")) &&
			!bytes.Equal(funcName, []byte("loadfile")) {
			continue
		}

		if node.Extra == 0 || int(node.Extra) >= len(doc.Tree.ExtraList) {
			continue
		}

		argID := doc.Tree.ExtraList[node.Extra]
		res, ok := doc.evalNode(argID, 0)
		if !ok || res.kind != ast.KindString {
			continue
		}

		startLine, startCol := doc.Tree.Position(funcNode.Start)
		endLine, endCol := doc.Tree.Position(funcNode.End)

		// Resolve the module path relative to the document's directory,
		// falling back to workspace root.
		basePath := s.uriToPath(uri)
		if basePath == "" {
			basePath = s.lowerRootPath
		}

		documentDir := filepath.Dir(basePath)

		// Try .lua extension if not already present.
		resolvedPath := filepath.Join(documentDir, res.str)
		if filepath.Ext(resolvedPath) == "" {
			resolvedPath += ".lua"
		}

		targetURI := s.pathToURI(resolvedPath)

		links = append(links, DocumentLink{
			Range: Range{
				Start: Position{Line: startLine, Character: startCol},
				End:   Position{Line: endLine, Character: endCol},
			},
			Target:  targetURI,
			Tooltip: string(funcName) + "(\"" + res.str + "\")",
		})
	}

	WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: links})
}

// handleDocumentLinkResolve resolves additional information for a document link.
// Since paths are already resolved eagerly in handleDocumentLink, this is a pass-through.
func (s *Server) handleDocumentLinkResolve(req Request) {
	var link DocumentLink

	if err := json.Unmarshal(req.Params, &link); err != nil {
		return
	}

	WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: link})
}

func (s *Server) handlePrepareCallHierarchy(req Request) {
	var params CallHierarchyPrepareParams

	err := json.Unmarshal(req.Params, &params)
	if err != nil {
		return
	}

	uri := s.normalizeURI(params.TextDocument.URI)

	doc, ok := s.Documents[uri]
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	offset := doc.Tree.Offset(params.Position.Line, params.Position.Character)

	ctx := s.resolveSymbolAt(uri, offset)
	if ctx == nil || ctx.TargetDoc == nil || ctx.TargetDefID == ast.InvalidNode {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	item := s.buildCallHierarchyItemFromDef(ctx.TargetURI, ctx.TargetDoc, ctx.TargetDefID)

	WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: []CallHierarchyItem{item}})
}

func (s *Server) handleCallHierarchyIncomingCalls(req Request) {
	var params CallHierarchyIncomingCallsParams

	err := json.Unmarshal(req.Params, &params)
	if err != nil {
		return
	}

	data, ok := params.Item.Data.(map[string]any)
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	uri, _ := data["uri"].(string)
	defIDFloat, _ := data["defId"].(float64)
	defID := ast.NodeID(defIDFloat)

	doc, ok := s.Documents[uri]
	if !ok || defID == ast.InvalidNode || int(defID) >= len(doc.Tree.Nodes) {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	ctx := s.resolveSymbolNode(uri, doc, defID)
	if ctx == nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	locations := s.getReferences(ctx, false)

	callers := make(map[CallerKey][]Range)

	for _, loc := range locations {
		refDoc := s.Documents[loc.URI]
		if refDoc == nil {
			continue
		}

		offset := refDoc.Tree.Offset(loc.Range.Start.Line, loc.Range.Start.Character)

		refID := refDoc.Tree.NodeAt(offset)
		if refID == ast.InvalidNode {
			continue
		}

		pID := refDoc.Tree.Nodes[refID].Parent
		if pID == ast.InvalidNode || int(pID) >= len(refDoc.Tree.Nodes) {
			continue
		}

		pNode := refDoc.Tree.Nodes[pID]

		isCall := false
		callNodeID := ast.InvalidNode

		if pNode.Kind == ast.KindCallExpr && pNode.Left == refID {
			isCall = true
			callNodeID = pID
		} else if pNode.Kind == ast.KindMethodCall && pNode.Right == refID {
			isCall = true
			callNodeID = pID
		} else if pNode.Kind == ast.KindMemberExpr {
			gpID := refDoc.Tree.Nodes[pID].Parent
			if gpID != ast.InvalidNode && int(gpID) < len(refDoc.Tree.Nodes) {
				gpNode := refDoc.Tree.Nodes[gpID]
				if gpNode.Kind == ast.KindCallExpr && gpNode.Left == pID {
					isCall = true
					callNodeID = gpID
				}
			}
		}

		if isCall {
			enclosingFuncDefID := s.getEnclosingFunctionDef(refDoc, callNodeID)

			cKey := CallerKey{URI: loc.URI, Def: enclosingFuncDefID}

			callers[cKey] = append(callers[cKey], getNodeRange(refDoc.Tree, callNodeID))
		}
	}

	var result []CallHierarchyIncomingCall

	for key, ranges := range callers {
		cDoc := s.Documents[key.URI]
		if cDoc == nil {
			continue
		}

		item := s.buildCallHierarchyItemFromDef(key.URI, cDoc, key.Def)

		result = append(result, CallHierarchyIncomingCall{
			From:       item,
			FromRanges: ranges,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i].From, result[j].From
		return callHierarchyItemLess(a, b)
	})
	for i := range result {
		sort.Slice(result[i].FromRanges, func(a, b int) bool {
			return callHierarchyRangeLess(result[i].FromRanges[a], result[i].FromRanges[b])
		})
	}

	if result == nil {
		result = []CallHierarchyIncomingCall{}
	}

	WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: result})
}

func (s *Server) handleCallHierarchyOutgoingCalls(req Request) {
	var params CallHierarchyOutgoingCallsParams

	err := json.Unmarshal(req.Params, &params)
	if err != nil {
		return
	}

	data, ok := params.Item.Data.(map[string]any)
	if !ok {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	uri, _ := data["uri"].(string)
	defIDFloat, _ := data["defId"].(float64)
	defID := ast.NodeID(defIDFloat)

	doc, ok := s.Documents[uri]
	if !ok || defID == ast.InvalidNode || int(defID) >= len(doc.Tree.Nodes) {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})

		return
	}

	var root ast.NodeID

	valID := doc.getAssignedValue(defID)

	if valID != ast.InvalidNode && int(valID) < len(doc.Tree.Nodes) && doc.Tree.Nodes[valID].Kind == ast.KindFunctionExpr {
		root = valID
	} else if doc.Tree.Nodes[defID].Kind == ast.KindFile || doc.Tree.Nodes[defID].Kind == ast.KindFunctionExpr {
		root = defID
	} else {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: []CallHierarchyOutgoingCall{}})

		return
	}

	targets := make(map[TargetKey][]Range)

	var walk func(id ast.NodeID)

	walk = func(id ast.NodeID) {
		if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
			return
		}

		node := doc.Tree.Nodes[id]

		if id != root && node.Kind == ast.KindFunctionExpr {
			return
		}

		if node.Kind == ast.KindCallExpr || node.Kind == ast.KindMethodCall {
			var identID ast.NodeID

			if node.Kind == ast.KindCallExpr {
				if int(node.Left) < len(doc.Tree.Nodes) {
					switch doc.Tree.Nodes[node.Left].Kind {
					case ast.KindIdent:
						identID = node.Left
					case ast.KindMemberExpr:
						identID = doc.Tree.Nodes[node.Left].Right
					}
				}
			} else {
				identID = node.Right
			}

			if identID != ast.InvalidNode && int(identID) < len(doc.Tree.Nodes) {
				ctx := s.resolveSymbolNode(uri, doc, identID)
				if ctx != nil && ctx.TargetDefID != ast.InvalidNode && ctx.TargetDoc != nil {
					tKey := TargetKey{URI: ctx.TargetURI, Def: ctx.TargetDefID}

					targets[tKey] = append(targets[tKey], getNodeRange(doc.Tree, id))
				}
			}
		}

		walk(node.Left)
		walk(node.Right)

		for i := uint32(0); i < node.Count; i++ {
			if node.Extra+uint32(i) < uint32(len(doc.Tree.ExtraList)) {
				walk(doc.Tree.ExtraList[node.Extra+uint32(i)])
			}
		}
	}

	walk(root)

	var result []CallHierarchyOutgoingCall

	for key, ranges := range targets {
		tDoc := s.Documents[key.URI]
		if tDoc == nil {
			continue
		}

		item := s.buildCallHierarchyItemFromDef(key.URI, tDoc, key.Def)

		result = append(result, CallHierarchyOutgoingCall{
			To:         item,
			FromRanges: ranges,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		return callHierarchyItemLess(result[i].To, result[j].To)
	})
	for i := range result {
		sort.Slice(result[i].FromRanges, func(a, b int) bool {
			return callHierarchyRangeLess(result[i].FromRanges[a], result[i].FromRanges[b])
		})
	}

	if result == nil {
		result = []CallHierarchyOutgoingCall{}
	}

	WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: result})
}

func callHierarchyItemLess(a, b CallHierarchyItem) bool {
	if a.URI != b.URI {
		return a.URI < b.URI
	}
	if callHierarchyRangeLess(a.SelectionRange, b.SelectionRange) {
		return true
	}
	if callHierarchyRangeLess(b.SelectionRange, a.SelectionRange) {
		return false
	}
	return a.Name < b.Name
}

func callHierarchyRangeLess(a, b Range) bool {
	if a.Start.Line != b.Start.Line {
		return a.Start.Line < b.Start.Line
	}
	if a.Start.Character != b.Start.Character {
		return a.Start.Character < b.Start.Character
	}
	if a.End.Line != b.End.Line {
		return a.End.Line < b.End.Line
	}
	return a.End.Character < b.End.Character
}

func (s *Server) buildCallHierarchyItemFromDef(uri string, doc *Document, defID ast.NodeID) CallHierarchyItem {
	if defID == ast.InvalidNode || int(defID) >= len(doc.Tree.Nodes) {
		return CallHierarchyItem{}
	}

	valID := doc.getAssignedValue(defID)
	isFunc := valID != ast.InvalidNode && int(valID) < len(doc.Tree.Nodes) && doc.Tree.Nodes[valID].Kind == ast.KindFunctionExpr

	node := doc.Tree.Nodes[defID]

	var name string

	if node.Start <= node.End && node.End <= uint32(len(doc.Source())) {
		name = ast.String(doc.Source()[node.Start:node.End])
	}

	if name == "" {
		name = s.message("symbol.error")
	}

	kind := SymbolKindVariable

	if isFunc {
		kind = SymbolKindFunction

		if node.Parent != ast.InvalidNode && int(node.Parent) < len(doc.Tree.Nodes) {
			if doc.Tree.Nodes[node.Parent].Kind == ast.KindMethodName || doc.Tree.Nodes[node.Parent].Kind == ast.KindRecordField {
				kind = SymbolKindMethod
			}
		}
	}

	switch node.Kind {
	case ast.KindFile:
		name = s.message("symbol.main")
		kind = SymbolKindFile
	case ast.KindFunctionExpr:
		name = s.message("symbol.anonymous")
		kind = SymbolKindFunction
	}

	selRange := getNodeRange(doc.Tree, defID)
	fullRange := selRange

	if isFunc {
		fullRange = getNodeRange(doc.Tree, valID)
	} else if node.Kind == ast.KindFile {
		fullRange = Range{
			Start: Position{Line: 0, Character: 0},
			End:   selRange.Start,
		}

		if len(doc.Tree.LineOffsets) > 0 {
			lastLine := uint32(len(doc.Tree.LineOffsets) - 1)
			lastCol := uint32(len(doc.Source())) - doc.Tree.LineOffsets[lastLine]

			fullRange.End = Position{Line: lastLine, Character: lastCol}
		}
	}

	var detail string

	if uri != "" {
		detail = filepath.Base(doc.Path)
	}

	var tags []SymbolTag

	if isDep, _ := doc.HasDeprecatedTag(defID); isDep {
		tags = append(tags, SymbolTagDeprecated)
	}

	return CallHierarchyItem{
		Name:           name,
		Kind:           kind,
		Tags:           tags,
		Detail:         detail,
		URI:            uri,
		Range:          fullRange,
		SelectionRange: selRange,
		Data: map[string]any{
			"uri":   uri,
			"defId": float64(defID),
		},
	}
}

func (s *Server) getDocumentHighlights(uri string, doc *Document, ctx *SymbolContext) []DocumentHighlight {
	var highlights []DocumentHighlight

	addHighlight := func(nodeID ast.NodeID, kind DocumentHighlightKind) {
		if nodeID == ast.InvalidNode || int(nodeID) >= len(doc.Tree.Nodes) {
			return
		}

		node := doc.Tree.Nodes[nodeID]

		sLine, sCol := doc.Tree.Position(node.Start)
		eLine, eCol := doc.Tree.Position(node.End)

		highlights = append(highlights, DocumentHighlight{
			Range: Range{
				Start: Position{Line: sLine, Character: sCol},
				End:   Position{Line: eLine, Character: eCol},
			},
			Kind: kind,
		})
	}

	if ctx.TargetDefID != ast.InvalidNode && ctx.TargetURI == uri {
		for i, def := range doc.Resolver.References {
			if def == ctx.TargetDefID {
				kind := ReadHighlight

				if ast.NodeID(i) == ctx.TargetDefID || isWriteAccess(doc.Tree, ast.NodeID(i)) {
					kind = WriteHighlight
				}

				addHighlight(ast.NodeID(i), kind)
			}
		}
	} else if ctx.RecDefID != ast.InvalidNode && ctx.TargetURI == uri {
		for _, fd := range doc.Resolver.FieldDefs {
			if fd.ReceiverDef == ctx.RecDefID && fd.PropHash == ctx.GKey.PropHash && fd.ReceiverHash == ctx.GKey.ReceiverHash {
				addHighlight(fd.NodeID, WriteHighlight)
			}
		}

		for _, pf := range doc.Resolver.PendingFields {
			if pf.ReceiverDef == ctx.RecDefID && pf.PropHash == ctx.GKey.PropHash && pf.ReceiverHash == ctx.GKey.ReceiverHash {
				kind := ReadHighlight

				if isWriteAccess(doc.Tree, pf.PropNodeID) {
					kind = WriteHighlight
				}

				addHighlight(pf.PropNodeID, kind)
			}
		}
	}

	for ref := range s.iterateGlobalReferences(ctx) {
		if ref.URI == uri {
			kind := ReadHighlight

			if isWriteAccess(ref.Doc.Tree, ref.NodeID) {
				kind = WriteHighlight
			} else {
				if int(ref.NodeID) < len(ref.Doc.Tree.Nodes) {
					pID := ref.Doc.Tree.Nodes[ref.NodeID].Parent

					if pID != ast.InvalidNode && int(pID) < len(ref.Doc.Tree.Nodes) {
						pNode := ref.Doc.Tree.Nodes[pID]
						if pNode.Kind == ast.KindFunctionStmt || pNode.Kind == ast.KindLocalFunction {
							kind = WriteHighlight
						}
					}
				}
			}

			addHighlight(ref.NodeID, kind)
		}
	}

	if len(highlights) == 0 {
		addHighlight(ctx.IdentNodeID, WriteHighlight)
	}

	slices.SortFunc(highlights, func(a, b DocumentHighlight) int {
		return cmp.Or(
			cmp.Compare(a.Range.Start.Line, b.Range.Start.Line),
			cmp.Compare(a.Range.Start.Character, b.Range.Start.Character),
		)
	})

	return slices.CompactFunc(highlights, func(a, b DocumentHighlight) bool {
		return a.Range.Start == b.Range.Start && a.Range.End == b.Range.End
	})
}

func (s *Server) getEnclosingFunctionDef(doc *Document, id ast.NodeID) ast.NodeID {
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return ast.InvalidNode
	}

	curr := doc.Tree.Nodes[id].Parent

	for curr != ast.InvalidNode && int(curr) < len(doc.Tree.Nodes) {
		node := doc.Tree.Nodes[curr]
		if node.Kind == ast.KindFunctionExpr {
			pID := node.Parent
			if pID != ast.InvalidNode && int(pID) < len(doc.Tree.Nodes) {
				pNode := doc.Tree.Nodes[pID]
				if pNode.Kind == ast.KindLocalFunction || pNode.Kind == ast.KindFunctionStmt {
					return pNode.Left
				} else if pNode.Kind == ast.KindRecordField {
					return pNode.Left
				} else if pNode.Kind == ast.KindExprList {
					gpID := pNode.Parent
					if gpID != ast.InvalidNode && int(gpID) < len(doc.Tree.Nodes) {
						gpNode := doc.Tree.Nodes[gpID]
						if (gpNode.Kind == ast.KindAssign || gpNode.Kind == ast.KindLocalAssign) && gpNode.Right == pID {
							idx := -1

							for i := uint32(0); i < pNode.Count; i++ {
								if pNode.Extra+uint32(i) < uint32(len(doc.Tree.ExtraList)) && doc.Tree.ExtraList[pNode.Extra+uint32(i)] == curr {
									idx = int(i)

									break
								}
							}

							if idx != -1 {
								lhs := doc.Tree.Nodes[gpNode.Left]
								if uint32(idx) < lhs.Count && lhs.Extra+uint32(idx) < uint32(len(doc.Tree.ExtraList)) {
									return doc.Tree.ExtraList[lhs.Extra+uint32(idx)]
								}
							}
						}
					}
				}
			}

			return curr
		} else if node.Kind == ast.KindFile {
			return curr
		}

		curr = node.Parent
	}

	return doc.Tree.Root
}
