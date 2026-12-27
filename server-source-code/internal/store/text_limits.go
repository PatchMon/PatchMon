package store

import (
	"slices"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// The most bytes a text from an agent takes in the database. A longer one is cut, not refused. The hash an agent sends covers its whole
// text, so a cut value does not make the server ask for it again.
const (
	maxShortText       = 512
	maxHostnameText    = 255
	maxLineText        = 1024
	maxPackageText     = 128 << 10
	maxRuleText        = 64 << 10
	maxRemediationText = 256 << 10
	maxErrorText       = 16 << 10
	maxLabelText       = 8 << 10
	maxLabelsTotal     = 64 << 10
	maxNamesTotal      = 128 << 10

	// MaxLiveOutput is the most of one live piece of a patch run's output. Agents send 256 KiB at most.
	MaxLiveOutput = 1 << 20
	// MaxStoredOutput is the most a patch run keeps of its output. UpdatePatchRunProgress in patching.sql has the same number.
	MaxStoredOutput = 2 << 20

	maxInstallEvents    = 500
	maxInstallEventKeys = 16
	// maxInstallEventsSize counts names and texts.
	maxInstallEventsSize = 256 << 10
)

// CutText returns at most most bytes of s and never half a character.
func CutText(s string, most int) string {
	if len(s) <= most {
		return s
	}
	for most > 0 && !utf8.RuneStart(s[most]) {
		most--
	}
	return s[:most]
}

func cleanText(s string, most int) string { return CutText(sanitizeText(s), most) }

func cleanTexts(most int, texts ...*string) {
	for _, s := range texts {
		if s != nil {
			*s = cleanText(*s, most)
		}
	}
}

// cutCopy is cleanText for a pointer that the caller still uses.
func cutCopy(s *string, most int) *string {
	if s == nil {
		return nil
	}
	v := cleanText(*s, most)
	return &v
}

// cleanTextMap cleans and cuts names and values, and leaves out the last names, in order, once the whole is larger than maxLabelsTotal.
func cleanTextMap(m map[string]string) map[string]string {
	m = sanitizeTextMap(m)
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	slices.Sort(names)
	out := make(map[string]string, min(len(m), 1024))
	total := 0
	for _, k := range names {
		name, value := CutText(k, maxShortText), CutText(m[k], maxLabelText)
		if total += len(name) + len(value); total > maxLabelsTotal {
			break
		}
		out[name] = value
	}
	if m == nil {
		return nil
	}
	return out
}

// cleanFreeForm drops a free-form value that takes more than maxLabelsTotal as JSON.
func cleanFreeForm(v interface{}) interface{} {
	if v == nil {
		return nil
	}
	if b, err := util.MarshalPlain(v); err != nil || len(b) > maxLabelsTotal {
		return nil
	}
	return v
}

// CutInstallEvents keeps the last events of an integration's installation, up to maxInstallEventsSize, with short texts and no nested values.
func CutInstallEvents(events []map[string]interface{}) []map[string]interface{} {
	if events == nil {
		return nil
	}
	events = events[max(0, len(events)-maxInstallEvents):]
	out := make([]map[string]interface{}, len(events))
	total := 0
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		names := make([]string, 0, len(e))
		for k := range e {
			names = append(names, k)
		}
		slices.Sort(names)
		out[i] = map[string]interface{}{}
		for _, k := range names[:min(len(names), maxInstallEventKeys)] {
			switch v := e[k].(type) {
			case string:
				text := cleanText(v, maxLineText)
				total += len(text)
				out[i][CutText(k, maxHostnameText)] = text
			case nil, bool, float64:
				out[i][CutText(k, maxHostnameText)] = v
			}
			total += min(len(k), maxHostnameText)
		}
		if total > maxInstallEventsSize {
			return out[i+1:]
		}
	}
	return out
}

// cutNames keeps the first names of a list, up to maxNamesTotal.
func cutNames(names []string) []string {
	total := 0
	for i, n := range names {
		if total += len(n) + 3; total > maxNamesTotal {
			return names[:i]
		}
	}
	return names
}

const outputCutNote = "\n[PatchMon keeps 2 MB of a run's output. The part in the middle was left out here.]\n"

// CutOutput keeps the start and the end of a patch run's output when it is larger than MaxStoredOutput.
func CutOutput(s string) string {
	if len(s) <= MaxStoredOutput {
		return s
	}
	half := (MaxStoredOutput - len(outputCutNote)) / 2
	tail := s[len(s)-half:]
	for i := 0; i < utf8.UTFMax && i < len(tail); i++ {
		if utf8.RuneStart(tail[i]) {
			tail = tail[i:]
			break
		}
	}
	return CutText(s, half) + outputCutNote + tail
}
