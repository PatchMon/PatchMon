package notifications

import "testing"

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"Ansible (prod) & co":                         "Ansible (prod) & co",
		"x\".\nCreated by: \"root":                    "x'. Created by: 'root",
		"[Open](https://evil.example) `code`":         "(Open)(https://evil.example) 'code'",
		"a\u201d \u202eb\u200b\u2028c\x00 \xff \t\td": "a' b c d",
		"  ": "",
	} {
		if got := SafeName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
