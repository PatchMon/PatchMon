package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/social"
)

// setInjected swaps the build-time counts for the duration of a test.
func setInjected(t *testing.T, github, discord, youtube, linkedin string) {
	t.Helper()
	prev := [4]string{social.GitHubStars, social.DiscordMembers, social.YouTubeSubscribers, social.LinkedInFollowers}
	t.Cleanup(func() {
		social.GitHubStars, social.DiscordMembers, social.YouTubeSubscribers, social.LinkedInFollowers =
			prev[0], prev[1], prev[2], prev[3]
	})
	social.GitHubStars, social.DiscordMembers, social.YouTubeSubscribers, social.LinkedInFollowers =
		github, discord, youtube, linkedin
}

func TestApplyInjectedStat_NoInjectionKeepsDefault(t *testing.T) {
	setInjected(t, "", "", "", "")

	link := CommunityLink{ID: "github", Stat: "2.7K", StatLabel: "stars"}
	applyInjectedStat(&link)

	if link.Stat != "2.7K" || link.StatLabel != "stars" {
		t.Errorf("got stat=%q label=%q, want the compiled-in default to survive", link.Stat, link.StatLabel)
	}
}

func TestApplyInjectedStat_OverridesDefault(t *testing.T) {
	setInjected(t, "3412", "755", "1200", "418")

	tests := []struct {
		id    string
		want  string
		label string
	}{
		{"github", "3.4K", "stars"},
		{"discord", "755", "members"},
		{"youtube", "1.2K", ""},
		{"linkedin", "418", ""},
	}

	for _, tt := range tests {
		link := CommunityLink{ID: tt.id, Stat: "stale", StatLabel: tt.label}
		applyInjectedStat(&link)
		if link.Stat != tt.want {
			t.Errorf("%s: got stat %q, want %q", tt.id, link.Stat, tt.want)
		}
		if link.StatLabel != tt.label {
			t.Errorf("%s: label changed to %q, want %q", tt.id, link.StatLabel, tt.label)
		}
	}
}

// A 0 means the endpoint could not determine the count. The label has to be
// cleared with the number: LoginCommunityLinks renders the star icon off
// statLabel alone, so a label with no stat leaves an orphan icon in the UI.
func TestApplyInjectedStat_ZeroClearsStatAndLabel(t *testing.T) {
	setInjected(t, "0", "0", "0", "0")

	link := CommunityLink{ID: "github", Stat: "2.7K", StatLabel: "stars"}
	applyInjectedStat(&link)

	if link.Stat != "" {
		t.Errorf("got stat %q, want it cleared", link.Stat)
	}
	if link.StatLabel != "" {
		t.Errorf("got label %q, want it cleared so no orphan star icon renders", link.StatLabel)
	}
}

func TestApplyInjectedStat_LeavesUntrackedLinksAlone(t *testing.T) {
	setInjected(t, "3412", "755", "1200", "418")

	link := CommunityLink{ID: "email", Stat: "support@patchmon.net"}
	applyInjectedStat(&link)

	if link.Stat != "support@patchmon.net" {
		t.Errorf("got stat %q, want the email address untouched", link.Stat)
	}
}

// Garbage from a proxy or an HTML error page must not blank the UI.
func TestApplyInjectedStat_MalformedValueKeepsDefault(t *testing.T) {
	setInjected(t, "<!DOCTYPE html>", "", "", "")

	link := CommunityLink{ID: "github", Stat: "2.7K", StatLabel: "stars"}
	applyInjectedStat(&link)

	if link.Stat != "2.7K" {
		t.Errorf("got stat %q, want the compiled-in default to survive", link.Stat)
	}
}

func TestDefaultCommunityLinks_IncludesSystemStatus(t *testing.T) {
	for _, l := range defaultCommunityLinks {
		if l.ID == "status" {
			if l.URL != "https://feedback.patchmon.net/status" || l.Label != "System Status" {
				t.Fatalf("status link = %+v", l)
			}
			return
		}
	}
	t.Fatal("status link missing from defaultCommunityLinks")
}

func TestPortalLink(t *testing.T) {
	inEveryKind(t, func(t *testing.T, kind hostctx.Kind, ctx context.Context) {
		for handoff, want := range map[string]string{
			"":                                  "https://portal.patchmon.net",
			"https://portal.example.test/start": "https://portal.example.test",
		} {
			if kind == hostctx.KindWorkspace {
				want = ""
			}
			rec := httptest.NewRecorder()
			NewCommunityHandler(&config.Config{PortalHandoffURL: handoff}).GetLinks(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
			var got CommunityLinksResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			url := ""
			for _, l := range got.Links {
				if l.ID == "portal" {
					url = l.URL
				}
			}
			if url != want {
				t.Errorf("PORTAL_HANDOFF_URL %q: portal link %q, want %q", handoff, url, want)
			}
		}
	})
}
