package util

import (
	"bytes"
	"encoding/json"
)

// MarshalPlain is json.Marshal without HTML escaping, for JSON that goes to the database or Redis. Escaped, <, > and & take six bytes each.
func MarshalPlain(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
