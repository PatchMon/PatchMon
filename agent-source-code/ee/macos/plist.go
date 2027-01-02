package macos

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ReadPlist converts any plist format to XML with plutil and decodes it. JSON is
// not used because plutil cannot express <date> or <data> values in JSON.
func ReadPlist(path string) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), quickTimeout)
	defer cancel()
	return ReadPlistContext(ctx, path)
}

// ReadPlistContext is ReadPlist bounded by the caller's context.
func ReadPlistContext(ctx context.Context, path string) (any, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("property lists are read only on macOS")
	}
	cmd := exec.CommandContext(ctx, PlutilPath, "-convert", "xml1", "-o", "-", "--", path)
	cmd.WaitDelay = killDelay
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("plutil %s: %w", path, err)
	}
	return ParsePlistXML(out)
}

// ParsePlistXML decodes an XML property list into string, bool, int64, float64,
// time.Time, []byte, []any and map[string]any values.
func ParsePlistXML(data []byte) (any, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, errors.New("plist: no root element")
			}
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local == "plist" {
			continue
		}
		return decodePlistValue(dec, se)
	}
}

func decodePlistValue(dec *xml.Decoder, se xml.StartElement) (any, error) {
	switch se.Name.Local {
	case "dict":
		out := map[string]any{}
		var key string
		haveKey := false
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "key" {
					k, err := elementText(dec)
					if err != nil {
						return nil, err
					}
					key, haveKey = k, true
					continue
				}
				v, err := decodePlistValue(dec, t)
				if err != nil {
					return nil, err
				}
				if !haveKey {
					return nil, errors.New("plist: dict value without key")
				}
				out[key] = v
				haveKey = false
			case xml.EndElement:
				return out, nil
			}
		}
	case "array":
		out := []any{}
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				v, err := decodePlistValue(dec, t)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			case xml.EndElement:
				return out, nil
			}
		}
	case "true", "false":
		if err := dec.Skip(); err != nil {
			return nil, err
		}
		return se.Name.Local == "true", nil
	}

	text, err := elementText(dec)
	if err != nil {
		return nil, err
	}
	switch se.Name.Local {
	case "string":
		return text, nil
	case "integer":
		return strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	case "real":
		return strconv.ParseFloat(strings.TrimSpace(text), 64)
	case "date":
		return time.Parse(time.RFC3339, strings.TrimSpace(text))
	case "data":
		return base64.StdEncoding.DecodeString(strings.Join(strings.Fields(text), ""))
	}
	return nil, fmt.Errorf("plist: unsupported element <%s>", se.Name.Local)
}

func elementText(dec *xml.Decoder) (string, error) {
	var b strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.StartElement:
			return "", fmt.Errorf("plist: unexpected <%s> inside text element", t.Name.Local)
		case xml.EndElement:
			return b.String(), nil
		}
	}
}
