package macos

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
)

const hostReenrolledEvent = "host_reenrolled"

var macOSUsernamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// sharesParentDomain reports whether serverHost sits under requestHost's parent domain,
// so a move between contexts of one deployment does not name the other context.
func sharesParentDomain(serverHost, requestHost string) bool {
	strip := func(h string) string {
		h = strings.ToLower(strings.TrimSuffix(h, "."))
		if host, _, err := net.SplitHostPort(h); err == nil {
			return host
		}
		return h
	}
	server, request := strip(serverHost), strip(requestHost)
	if server == "" || request == "" || net.ParseIP(request) != nil {
		return false
	}
	_, parent, ok := strings.Cut(request, ".")
	if !ok || !strings.Contains(parent, ".") {
		return false
	}
	return server == parent || strings.HasSuffix(server, "."+parent)
}

func buildReenrolmentEvent(host *models.Host, req handler.MacOSReenrolmentNotice, requestHost string) notifications.Event {
	server := serverOrigin(req.NewServerURL)
	destination := "an unknown server"
	if u, err := url.Parse(server); err == nil && u.Host != "" {
		if sharesParentDomain(u.Host, requestHost) {
			server = ""
			destination = "another PatchMon server"
		} else {
			destination = u.Host
		}
	}
	user := cleanNoticeField(req.MacOSUser, 64)
	if !macOSUsernamePattern.MatchString(user) {
		user = ""
	}
	byUser := user
	if byUser == "" {
		byUser = "an unknown user"
	}
	severity := "warning"
	if req.SameServer {
		severity = "informational"
	}
	return notifications.Event{
		Type:          hostReenrolledEvent,
		Severity:      severity,
		Title:         fmt.Sprintf("Host Re-enrolled - %s", host.FriendlyName),
		Message:       fmt.Sprintf("Re-enrolled to %s by %s", destination, byUser),
		ReferenceType: "host",
		ReferenceID:   host.ID,
		Metadata: map[string]interface{}{
			"host_id":       host.ID,
			"host_name":     host.FriendlyName,
			"new_server":    server,
			"same_server":   req.SameServer,
			"macos_user":    user,
			"agent_version": cleanNoticeField(req.AgentVersion, 64),
			"method":        cleanNoticeField(req.Method, 32),
		},
	}
}

// serverOrigin keeps only scheme and host, so credentials, paths and query strings are never stored.
func serverOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	host := cleanNoticeField(u.Host, 253)
	if host != u.Host {
		return ""
	}
	return u.Scheme + "://" + host
}

func cleanNoticeField(s string, maxRunes int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if runes := []rune(s); len(runes) > maxRunes {
		s = string(runes[:maxRunes])
	}
	return s
}
