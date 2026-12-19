package mcpserver

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode"
)

const (
	maxOAuthBody      = 16 << 10
	maxOAuthJSONDepth = 32
)

func BoundOAuthInput(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.RawQuery) > maxAuthorizeQuery {
			refuseInput(w, r, http.StatusBadRequest)
			return
		}
		if r.ContentLength > maxOAuthBody {
			refuseInput(w, r, http.StatusRequestEntityTooLarge)
			return
		}
		form, err := inspectForm(w, r)
		if err != nil {
			if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
				refuseInput(w, r, http.StatusRequestEntityTooLarge)
				return
			}
			refuseInput(w, r, http.StatusBadRequest)
			return
		}
		for _, values := range form {
			for _, v := range values {
				if !boundedValue(v) {
					refuseInput(w, r, http.StatusBadRequest)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func refuseInput(w http.ResponseWriter, r *http.Request, status int) {
	if r.URL.Path == "/oauth/authorize" {
		securityHeaders(w)
	}
	fail(w, status, "invalid_request")
}

// Parses a copy so the handler and fosite still parse the request exactly as before.
func inspectForm(w http.ResponseWriter, r *http.Request) (url.Values, error) {
	var body []byte
	if r.Body != nil && r.Body != http.NoBody {
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxOAuthBody))
		if err != nil {
			return nil, err
		}
		body = b
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	probe := r.Clone(r.Context())
	probe.Body = io.NopCloser(bytes.NewReader(body))
	probe.Form, probe.PostForm, probe.MultipartForm = nil, nil, nil
	if err := probe.ParseForm(); err != nil {
		return nil, err
	}
	err := probe.ParseMultipartForm(maxOAuthBody)
	if probe.MultipartForm != nil {
		_ = probe.MultipartForm.RemoveAll()
	}
	if err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return nil, err
	}
	return probe.Form, nil
}

// Mirrors go-jose's ParseSigned: whitespace stripped, "{" selects the JSON serialisation, otherwise compact.
func boundedValue(v string) bool {
	s := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, v)
	if jsonDepth([]byte(s)) > maxOAuthJSONDepth {
		return false
	}
	if strings.HasPrefix(s, "{") {
		return boundedDocument([]byte(s), true)
	}
	dots := strings.Count(s, ".")
	if dots != 2 && dots != 4 {
		return true
	}
	for _, part := range strings.SplitN(s, ".", dots+1) {
		if b, err := decodeSegment(part); err == nil && !boundedDocument(b, false) {
			return false
		}
	}
	return true
}

type jsonFrame struct{ object, expectKey bool }

// A token walk rather than a map decode, so every member name is seen, duplicates included.
func boundedDocument(b []byte, decodeStrings bool) bool {
	if jsonDepth(b) > maxOAuthJSONDepth {
		return false
	}
	if !decodeStrings && !bytes.Contains(b, []byte("jwk")) && !bytes.Contains(b, []byte("epk")) && bytes.IndexByte(b, '\\') < 0 {
		return true
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var stack []jsonFrame
	for {
		tok, err := dec.Token()
		if err != nil {
			return true
		}
		switch t := tok.(type) {
		case json.Delim:
			if t == '{' || t == '[' {
				stack = append(stack, jsonFrame{object: t == '{', expectKey: t == '{'})
				continue
			}
			stack = stack[:len(stack)-1]
		case string:
			if n := len(stack); n > 0 && stack[n-1].expectKey {
				if t == "jwk" || t == "epk" {
					return false
				}
				stack[n-1].expectKey = false
				continue
			}
			if decodeStrings {
				if raw, err := decodeSegment(t); err == nil && !boundedDocument(raw, false) {
					return false
				}
			}
		}
		n := len(stack)
		if n == 0 {
			return true
		}
		stack[n-1].expectKey = stack[n-1].object
	}
}

func decodeSegment(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

func jsonDepth(b []byte) int {
	depth, deepest := 0, 0
	inString, escaped := false, false
	for _, c := range b {
		switch {
		case escaped:
			escaped = false
		case inString:
			switch c {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
		case c == '"':
			inString = true
		case c == '{' || c == '[':
			depth++
			if depth > deepest {
				deepest = depth
				if deepest > maxOAuthJSONDepth {
					return deepest
				}
			}
		case (c == '}' || c == ']') && depth > 0:
			depth--
		}
	}
	return deepest
}
