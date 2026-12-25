package logref

import (
	"regexp"
	"strings"
	"testing"
)

const testAPIID = "patchmon_0123456789abcdef"

func TestAgent(t *testing.T) {
	got := Agent(testAPIID)
	if got != "2ef454685912" {
		t.Errorf("Agent = %q", got)
	}
	if got != Agent(testAPIID) || got == Agent(testAPIID+"0") {
		t.Error("the reference must be stable and differ between agents")
	}
	if Agent("") != "" {
		t.Error("an empty API ID has a reference")
	}
	if ref := Agent("x\nlevel=ERROR msg=forged"); !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(ref) {
		t.Errorf("caller input reached the log value: %q", ref)
	}
}

func TestPath(t *testing.T) {
	for in, want := range map[string]string{
		"/api/v1/ws/status/" + testAPIID:                      "/api/v1/ws/status/" + Agent(testAPIID),
		"/api/v1/ws/status/" + testAPIID + "/":                "/api/v1/ws/status/" + Agent(testAPIID),
		"//api//v1//ws//status//" + testAPIID:                 "//api//v1//ws//status//" + Agent(testAPIID),
		"/API/v1/WS/Status/" + testAPIID:                      "/API/v1/WS/Status/" + Agent(testAPIID),
		"//API/v1/Calendar-Feed//0d6c/secret.ics":             "//API/v1/Calendar-Feed/[redacted]",
		"/api/v1/ws/status/" + testAPIID + "/calendar-feed/x": "/api/v1/ws/status/" + Agent(testAPIID+"/calendar-feed/x"),
		"/api/v1/calendar-feed/0d6c/secret/ws/status/x":       "/api/v1/calendar-feed/[redacted]",
		"/api/v1/ws/status/summary":                           "/api/v1/ws/status/summary",
		"/api/v1/ws/status":                                   "/api/v1/ws/status",
		"/api/v1/ws/status/":                                  "/api/v1/ws/status/",
		"/api/v1/hosts/0d6c1f3e":                              "/api/v1/hosts/0d6c1f3e",
		"/api/v1/calendar-feed/0d6c/secret.ics":               "/api/v1/calendar-feed/[redacted]",
	} {
		if got := Path(in); got != want {
			t.Errorf("Path(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Path("/api/v1/ws/status/" + testAPIID + "/x"); strings.Contains(got, testAPIID) {
		t.Errorf("Path kept the API ID: %q", got)
	}
}

func TestLongPathsAreCutAndRedacted(t *testing.T) {
	const feedSecret = "c2VjcmV0LXNlY3JldA"
	long := strings.Repeat("x", 2*maxPath)
	for marker, secret := range map[string]string{"/ws/status/": testAPIID, "/calendar-feed/": feedSecret} {
		for pad := range maxPath + 50 {
			got := Path("/" + strings.Repeat("a", pad) + marker + secret + "/" + long)
			if strings.Contains(got, secret[:4]) || len(got) > maxPath+20 || !strings.HasSuffix(got, "...") {
				t.Fatalf("%s after %d bytes: %q", marker, pad, got)
			}
		}
		if got := Path("/api/v1" + marker + long + secret); strings.Contains(got, secret) || strings.Contains(got, "xxxx") {
			t.Errorf("%s with the secret at the end: %q", marker, got)
		}
	}
	if p := "/" + strings.Repeat("a", maxPath-1); Path(p) != p {
		t.Error("a path at the limit was cut")
	}
}

func TestLargePayloadsAreLoggedBySize(t *testing.T) {
	pad := maxPayload - len(`{"api_id":"","p":""}`) - len(testAPIID)
	at := `{"api_id":"` + testAPIID + `","p":"` + strings.Repeat("x", pad) + `"}`
	if got := Payload([]byte(at)); len(at) != maxPayload || !strings.HasPrefix(got, `{"agent_ref":"`+Agent(testAPIID)) || strings.Contains(got, testAPIID) {
		t.Errorf("payload of %d bytes: %.60s", len(at), got)
	}
	if got := Payload([]byte(at + " ")); got != "[65537 bytes]" {
		t.Errorf("payload over the limit: %.60s", got)
	}
}

func TestPayload(t *testing.T) {
	for in, want := range map[string]string{
		"":                "",
		`{"host_id":"h"}`: `{"host_id":"h"}`,
		`{"api_id":"` + testAPIID + `","hostId":"h"}`:            `{"agent_ref":"` + Agent(testAPIID) + `","hostId":"h"}`,
		`{"API_ID":"` + testAPIID + `"}`:                         `{"agent_ref":"` + Agent(testAPIID) + `"}`,
		`{"api_id":["` + testAPIID + `"]}`:                       `{}`,
		`{"apiId":"` + testAPIID + `"}`:                          `{"agent_ref":"` + Agent(testAPIID) + `"}`,
		`{"APIID":"` + testAPIID + `","n":12345678901234567890}`: `{"agent_ref":"` + Agent(testAPIID) + `","n":12345678901234567890}`,
		`{"a":{"b":[{"Api_Id":"` + testAPIID + `"},7]}}`:         `{"a":{"b":[{"agent_ref":"` + Agent(testAPIID) + `"},7]}}`,
		`[{"apiId":"` + testAPIID + `"}]`:                        `[{"agent_ref":"` + Agent(testAPIID) + `"}]`,
		`{"api_id":"` + testAPIID + `"} x`:                       "[40 bytes]",
		`"` + testAPIID + `"`:                                    "[27 bytes]",
		testAPIID:                                                "[25 bytes]",
	} {
		if got := Payload([]byte(in)); got != want {
			t.Errorf("Payload(%s) = %s, want %s", in, got, want)
		}
	}
}
