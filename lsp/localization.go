package lsp

import (
	"os"
	"strings"

	"github.com/FRFlo/lugo/localization"
)

func (s *Server) message(key string) string {
	return localization.Message(s.locale, key)
}

func mcpMessage(key string) string {
	return localization.Message(os.Getenv("LUGO_MCP_LOCALE"), key)
}

// stdlibDocumentation leaves documentation supplied by the workspace untouched.
func (s *Server) stdlibDocumentation(doc *Document, text string) string {
	if doc == nil || !strings.HasPrefix(doc.URI, embeddedStdlibURIPrefix) || strings.HasPrefix(strings.TrimPrefix(doc.URI, embeddedStdlibURIPrefix), "natives_") {
		return text
	}
	return localization.StdlibDocumentation(s.locale, text)
}

var frameworkDetailKeys = func() map[string]string {
	keys := make(map[string]string)
	for _, key := range []string{
		"framework.esx.event",
		"framework.esx.export",
		"framework.esx.callback",
		"framework.esx.player",
		"framework.esx.job",
		"framework.qb.event",
		"framework.qb.export",
		"framework.qb.callback",
		"framework.qb.player",
		"framework.qb.job",
		"framework.ox.event",
		"framework.ox.export",
		"framework.ox.callback",
		"framework.ox.player",
		"framework.ox.job",
	} {
		keys[localization.Message("", key)] = key
	}
	return keys
}()

func (s *Server) frameworkCompletionDetail(detail string) string {
	if key, ok := frameworkDetailKeys[detail]; ok {
		return s.message(key)
	}
	return detail
}
