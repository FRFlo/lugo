package lsp

import "strings"

// Decode the common Lua escapes in a partially typed short string.
var gtaPrefixEscapes = strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\'`, `'`, `\n`, "\n", `\r`, "\r", `\t`, "\t")

func gtaCompletionPrefix(source []byte, start, offset uint32) string {
	return gtaPrefixEscapes.Replace(string(source[start+1 : offset]))
}
