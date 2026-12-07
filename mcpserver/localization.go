package mcpserver

import (
	"encoding/json"
	"os"

	"github.com/FRFlo/lugo/localization"
)

type localizedJSONError struct {
	err  error
	text string
}

func (e localizedJSONError) Error() string { return e.text }
func (e localizedJSONError) Unwrap() error { return e.err }

func localizeJSONDecodeError(err error, data []byte) error {
	if err == nil {
		return nil
	}
	text := localization.JSONError(os.Getenv("LUGO_MCP_LOCALE"), data, err)
	if text == err.Error() {
		return err
	}
	return localizedJSONError{err: err, text: text}
}

func localizeJSONTypeError(err error) error {
	if _, ok := err.(*json.UnmarshalTypeError); !ok {
		return err
	}
	text := localization.JSONError(os.Getenv("LUGO_MCP_LOCALE"), nil, err)
	if text == err.Error() {
		return err
	}
	return localizedJSONError{err: err, text: text}
}

func (s *server) message(key string) string {
	return message(key)
}

func message(key string) string {
	return localization.Message(os.Getenv("LUGO_MCP_LOCALE"), key)
}
