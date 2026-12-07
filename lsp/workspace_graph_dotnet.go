package lsp

import (
	"bytes"
	"debug/pe"
	"path/filepath"
	"strings"

	"github.com/microsoft/go-winmd/winmd"
)

// graphDotNetDeclaration identifies the manifest entry that loaded an assembly.
func (s *Server) graphDotNetDeclaration(node *FiveMResourceGraphNode, path string, env FileEnv) (Location, string) {
	var best Location
	var name string
	for index, entries := range [][]FiveMResourceGraphExpansion{node.ClientEntries, node.ServerEntries, node.SharedEntries} {
		if []FileEnv{EnvClient, EnvServer, EnvShared}[index] != env {
			continue
		}
		for _, entry := range entries {
			if entry.Entry == nil || entry.Entry.EmittedName == "file" {
				continue
			}
			root, pattern := node.RootURI, entry.Pattern
			if entry.Kind == FiveMResourceGraphExpansionInclude {
				if s.FiveMResourceGraph == nil {
					continue
				}
				resource := s.FiveMResourceGraph.Resolve(entry.IncludeResource)
				if resource == nil {
					continue
				}
				root, pattern = resource.RootURI, entry.IncludePath
			} else if entry.Kind != FiveMResourceGraphExpansionLocal {
				continue
			}
			root = filepath.Clean(s.uriToPath(root))
			if real, err := filepath.EvalSymlinks(root); err == nil {
				root = real
			}
			pattern = normalizeFiveMAssetPath(pattern)
			if pattern == "" || fiveMAssetPathTraversal(pattern) || !pathWithinDirectory(path, root) {
				continue
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				continue
			}
			rel = filepath.ToSlash(rel)
			if pattern != rel && (!fiveMAssetIsGlob(pattern) || !fiveMAssetMatchGlob(pattern, rel)) {
				continue
			}
			loc := Location{URI: entry.Entry.SourceURI, Range: entry.Entry.ValueRange}
			if loc.URI != "" && (best.URI == "" || strings.Compare(loc.URI, best.URI) < 0 || loc.URI == best.URI && (loc.Range.Start.Line < best.Range.Start.Line || loc.Range.Start.Line == best.Range.Start.Line && loc.Range.Start.Character < best.Range.Start.Character)) {
				best = loc
				name = entry.Pattern
				if entry.Kind == FiveMResourceGraphExpansionInclude {
					name = entry.Include
				}
			}
		}
	}
	return best, name
}

// graphDotNetHandlers reads static EventHandler attributes without executing the assembly.
// shortcut: dynamically registered handlers require additional IL analysis.
func graphDotNetHandlers(data []byte) (names []string) {
	// Metadata belongs to the workspace and must not be allowed to crash the server.
	defer func() {
		if recover() != nil {
			names = nil
		}
	}()
	if len(data) == 0 || len(data) > 16<<20 {
		return nil
	}
	file, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	defer file.Close()
	metadata, err := winmd.New(file)
	if err != nil {
		return nil
	}
	decoder := winmd.NewCustomAttributeDecoder(metadata)
	for i := range metadata.Tables.CustomAttribute.Indices() {
		attribute, err := metadata.Tables.CustomAttribute.At(i)
		if err != nil || attribute.Parent.Tag != winmd.HasCustomAttribute_MethodDef || attribute.Type.Tag != winmd.CustomAttributeType_MemberRef {
			continue
		}
		member, err := metadata.Tables.MemberRef.At(attribute.Type.Index)
		if err != nil || member.Class.Tag != winmd.MemberRefParent_TypeRef {
			continue
		}
		typ, err := metadata.Tables.TypeRef.At(member.Class.Index)
		if err != nil || typ.Namespace.String() != "CitizenFX.Core" || typ.Name.String() != "EventHandlerAttribute" || member.Name.String() != ".ctor" {
			continue
		}
		value, err := decoder.Decode(attribute)
		if err != nil || len(value.FixedArguments) != 1 {
			continue
		}
		if name, ok := value.FixedArguments[0].Value.(string); ok && name != "" {
			names = append(names, name)
		}
	}
	return names
}
