package macos

import (
	"errors"
	"testing"
)

func TestParseScutilConsoleUser(t *testing.T) {
	out := `<dictionary> {
  GID : 20
  Name : alice
  SessionInfo : <array> {
    0 : <dictionary> {
      kCGSSessionUserIDKey : 999
      Name : nested
    }
  }
  UID : 501
}
`
	name, uid, gid, err := ParseScutilConsoleUser(out)
	if err != nil || name != "alice" || uid != 501 || gid != 20 {
		t.Fatalf("got %q %d %d %v", name, uid, gid, err)
	}
	for _, o := range []string{
		"<dictionary> {\n  Name : loginwindow\n  UID : 0\n}\n",
		"<dictionary> {\n  Name : root\n  UID : 0\n}\n",
		"  No such key\n",
	} {
		if _, _, _, err := ParseScutilConsoleUser(o); !errors.Is(err, ErrNoConsoleUser) {
			t.Errorf("expected ErrNoConsoleUser for %q, got %v", o, err)
		}
	}
}
