package portalhandoff

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
)

// Sign is the reference encoding of an assertion; the issuer is the client portal.
func Sign(priv ed25519.PrivateKey, kid string, c Claims) (string, error) {
	h, err := compactJSON(header{Alg: Algorithm, Kid: kid, Typ: TokenType})
	if err != nil {
		return "", err
	}
	p, err := compactJSON(c)
	if err != nil {
		return "", err
	}
	input := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	sig := ed25519.Sign(priv, []byte(input))
	return input + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func compactJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
