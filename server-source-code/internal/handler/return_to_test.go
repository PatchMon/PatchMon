package handler

import "testing"

func TestSafeReturnTo(t *testing.T) {
	ok := "/oauth/authorize?client_id=a&state=b"
	if safeReturnTo(ok) != ok {
		t.Fatal("rejected a consent path")
	}
	for _, bad := range []string{"", "/", "/dashboard", "/oauth/authorize", "/oauth/authorizex?a", "https://evil.example/oauth/authorize?a", "//evil.example/oauth/authorize?a", `/oauth/authorize?a\b`, "/oauth/authorize?a\nb", "/oauth/authorize?a\tb", "/oauth/authorize?a\x00", "/oauth/authorize?a\x7f", "/oauth/authorize?" + string(make([]byte, 4100))} {
		if safeReturnTo(bad) != "" {
			t.Fatalf("accepted %q", bad)
		}
	}
	if loginRedirect("", "/?oidc=success") != "/?oidc=success" || loginRedirect("//evil", "/x") != "/x" || loginRedirect(ok, "/x") != ok {
		t.Fatal("loginRedirect")
	}
}
