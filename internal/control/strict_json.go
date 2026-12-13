package control

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

var errBadRequestBody = errors.New("invalid request body")

// decodeStrictObject reads exactly one JSON object and nothing after it.
// Every key must be one of fields, appear once, be present and not be null.
// Each value is decoded into the pointer registered for its key, so a value
// of the wrong type is refused too. An admin change is never guessed from a
// half-understood body.
func decodeStrictObject(dec *json.Decoder, fields map[string]any) error {
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') {
		return errBadRequestBody
	}
	seen := map[string]bool{}
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		target, known := fields[key]
		if err != nil || !ok || !known || seen[key] {
			return errBadRequestBody
		}
		seen[key] = true
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return errBadRequestBody
		}
		if err := json.Unmarshal(raw, target); err != nil {
			return errBadRequestBody
		}
	}
	end, err := dec.Token()
	if err != nil || end != json.Delim('}') || len(seen) != len(fields) {
		return errBadRequestBody
	}
	if _, err := dec.Token(); err != io.EOF {
		return errBadRequestBody
	}
	return nil
}
