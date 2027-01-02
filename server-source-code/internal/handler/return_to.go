package handler

import "strings"

const returnToPrefix = "/oauth/authorize?"

func safeReturnTo(v string) string {
	if len(v) > 4096 || !strings.HasPrefix(v, returnToPrefix) || strings.Contains(v, `\`) {
		return ""
	}
	for i := 0; i < len(v); i++ {
		if c := v[i]; c < 0x20 || c == 0x7f {
			return ""
		}
	}
	return v
}

func loginRedirect(returnTo, fallback string) string {
	if rt := safeReturnTo(returnTo); rt != "" {
		return rt
	}
	return fallback
}
