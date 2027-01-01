package mcpserver

import (
	"context"
	"errors"
	"html/template"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/ory/fosite"
)

const claudeCodeMetadataID = "https://claude.ai/oauth/claude-code-client-metadata"

const registerHint = "a new client ID and the application's redirect URI. Then enter the same client ID in the application."

const mcpSettingsPath = "Settings → AI assistants (MCP)"

type clientRefusal int

const (
	clientUnknown clientRefusal = iota
	clientDisabled
	clientUntrusted
	clientUnreachable
	clientBusy
	clientRejected
)

type clientError struct{ refusal clientRefusal }

func (e clientError) Error() string { return fosite.ErrNotFound.Error() }
func (e clientError) Unwrap() error { return fosite.ErrNotFound }

type problemStep struct {
	Text  string
	Link  string
	Label string
	After string
	Code  []string
}

type problem struct {
	Status      int
	Code        string
	Description string
	Title       string
	Text        []string
	Steps       []problemStep
}

var problemPage = template.Must(template.New("problem").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Title}}</title><style>` + consentStyle + `</style><body><main><h1>{{.Title}}</h1>{{range .Text}}<p>{{.}}</p>{{end}}{{if .Steps}}<p><strong>What to do next</strong></p><ul>{{range .Steps}}<li>{{.Text}}{{if .Link}} <a href="{{.Link}}">{{.Label}}</a>{{.After}}{{end}}{{range .Code}}<code>{{.}}</code>{{end}}</li>{{end}}</ul>{{end}}<p>Error code: {{.Code}}</p></main></body></html>`))

func steps(texts ...string) []problemStep {
	out := make([]problemStep, 0, len(texts))
	for _, t := range texts {
		out = append(out, problemStep{Text: t})
	}
	return out
}

const startAgain = "Go back to the application and start the connection again."

var (
	problemSignedOut = problem{
		Status: http.StatusUnauthorized, Code: "unauthorized", Description: "Sign in to PatchMon first.",
		Title: "Your PatchMon sign-in has ended",
		Text:  []string{"You were signed out of PatchMon before the connection was approved, so no access was given."},
		Steps: steps("Sign in to PatchMon.", startAgain),
	}
	problemOrigin = problem{
		Status: http.StatusForbidden, Code: "invalid_origin", Description: "The request did not come from this PatchMon address.",
		Title: "This page was opened at a different address",
		Text:  []string{"The approval did not come from the address PatchMon uses for AI assistants, so no access was given."},
		Steps: steps("Open PatchMon at its usual address, then go back to the application and start the connection again.", "If it happens again, whoever runs the PatchMon server should check that MCP_ISSUER_URL and the reverse proxy use the same address as your browser."),
	}
	problemRequest = problem{
		Status: http.StatusBadRequest, Code: "invalid_request", Description: "The authorisation request is incomplete or not valid.",
		Title: "The connection request is not valid",
		Text:  []string{"The application sent a request that is incomplete or that PatchMon does not accept. No access was given."},
		Steps: steps(startAgain, "If it happens again, check that the application is up to date and that it uses the MCP URL shown in PatchMon."),
	}
	problemConsent = problem{
		Status: http.StatusBadRequest, Code: "invalid_consent", Description: "The approval has expired or was already used.",
		Title: "This approval has expired",
		Text:  []string{"An approval page works once, for 10 minutes, and only for the sign-in that opened it. No access was given by this request."},
		Steps: steps(startAgain),
	}
	problemPermissions = problem{
		Status: http.StatusForbidden, Code: "insufficient_permissions", Description: "This account cannot approve applications.",
		Title: "Your account cannot approve applications",
		Text:  []string{"Your account is inactive, its role is missing, or PatchMon is waiting for you to change your password or set up two-factor authentication."},
		Steps: steps("Open PatchMon and finish anything it asks you to do, then start the connection again.", "If PatchMon asks for nothing, ask an administrator to check your account and role."),
	}
	problemRedirect = problem{
		Status: http.StatusBadRequest, Code: "invalid_redirect_uri", Description: "The redirect URI is not registered for this client.",
		Title: "The return address does not match",
		Text:  []string{"The application asked PatchMon to send the access to an address that is not registered for it. No access was given."},
		Steps: steps("If you did not start this connection yourself, close this page.", "Otherwise, ask an administrator to compare the application's redirect URI with the ones listed in "+mcpSettingsPath+" → Clients. A redirect URI cannot be edited, so a different one needs a new client ID."),
	}
	problemServer = problem{
		Status: http.StatusInternalServerError, Code: "server_error", Description: "PatchMon could not complete the request.",
		Title: "PatchMon could not complete the request",
		Text:  []string{"Something went wrong on the PatchMon server. No access was given."},
		Steps: steps("Wait a minute, then go back to the application and start the connection again.", "If it happens again, ask whoever runs the PatchMon server to check its log."),
	}
	problemSwitchedOff = problem{
		Status: http.StatusNotFound, Code: "not_found", Description: "AI assistant access is switched off.",
		Title: "AI assistant access is switched off",
		Text:  []string{"This PatchMon no longer accepts connections from AI assistants. No access was given."},
		Steps: steps("An administrator can switch on Allow AI assistants in " + mcpSettingsPath + "."),
	}
)

func (p problem) as(code, description string) problem {
	p.Code, p.Description = code, description
	return p
}

func (p problem) withStatus(status int) problem {
	p.Status = status
	return p
}

func metadataHostname(id string) string {
	if u, ok := parseMetadataURL(id); ok {
		return u.Host
	}
	return ""
}

func (s *Server) clientProblem(ctx context.Context, id string, manager bool, err error) problem {
	p := problem{Status: http.StatusBadRequest, Code: "invalid_client"}
	refusal := clientUnknown
	if ce := (clientError{}); errors.As(err, &ce) {
		refusal = ce.refusal
	}
	from, site := "its publisher's site", "that site"
	if host := metadataHostname(id); host != "" {
		from, site = host, host
	}
	const register = "administrator can register the application by hand in " + mcpSettingsPath + " → Clients → Register client"
	const reason = "An administrator can see the reason in " + mcpSettingsPath + " → Activity, under Audit log."
	switch refusal {
	case clientDisabled:
		p.Description = "This client is disabled in PatchMon."
		p.Title = "This application is disabled"
		p.Text = []string{"An administrator has disabled this application in PatchMon, so it cannot be given access."}
		p.Steps = steps("Ask an administrator whether it may be used. They can enable it in " + mcpSettingsPath + " → Clients.")
	case clientUntrusted:
		p.Description = "PatchMon does not trust the address of this client's metadata document."
		p.Title = "PatchMon does not trust this application"
		p.Text = []string{"The application identifies itself with a document on " + from + ". This PatchMon server is not set up to trust that address."}
		p.Steps = steps("If you did not start this connection yourself, close this page.", "If you know and trust the application, an "+register+", with "+registerHint, "Whoever runs the PatchMon server can also add the document's address to MCP_CIMD_TRUSTED_PREFIXES, if they trust its publisher.")
	case clientUnreachable:
		p.Description = "PatchMon could not fetch this client's metadata document."
		p.Title = "PatchMon could not check this application"
		p.Text = []string{"To check who the application is, the PatchMon server has to fetch a document from " + from + ". It could not get it. The server may have no internet access, or the site may not be answering correctly."}
		p.Steps = steps("Whoever runs the PatchMon server can let it reach " + site + " directly over HTTPS (port 443). PatchMon tries again after 5 minutes.")
		if id == claudeCodeMetadataID {
			p.Steps = append(p.Steps,
				s.registerStep(ctx, manager, "Claude Code", "with this client ID and redirect URI:", "claude-code", "http://localhost:8080/callback"),
				problemStep{Text: "Then remove PatchMon from Claude Code and add it again with:", Code: []string{"claude mcp add --transport http --client-id claude-code --callback-port 8080 patchmon " + s.issuer(ctx) + Endpoint}})
		} else {
			p.Steps = append(p.Steps, s.registerStep(ctx, manager, "the application", "with "+registerHint))
		}
		p.Steps = append(p.Steps, steps(reason)...)
	case clientBusy:
		p.Description = "PatchMon is checking too many clients at the moment. Try again in a minute."
		p.Title = "PatchMon is busy checking other applications"
		p.Text = []string{"PatchMon checks a limited number of applications each minute, and that limit has been reached."}
		p.Steps = steps("Wait a minute, then go back to the application and start the connection again.")
	case clientRejected:
		p.Description = "PatchMon does not accept this client's metadata document."
		p.Title = "PatchMon cannot accept this application"
		p.Text = []string{"PatchMon fetched the document that describes the application from " + from + ", but it breaks a rule PatchMon applies to every application."}
		p.Steps = steps(reason, "The application's publisher has to correct the document. Until then, an "+register+", with "+registerHint)
	default:
		p.Description = "This client is not registered in PatchMon."
		p.Title = "PatchMon does not know this application"
		p.Text = []string{"The application's client ID is not registered in PatchMon."}
		p.Steps = steps("An "+register+". It needs the client ID the application uses and its redirect URI.", "If it is already registered, check that the application uses exactly the same client ID.")
	}
	return p
}

func (s *Server) registerStep(ctx context.Context, manager bool, name, details string, code ...string) problemStep {
	if !manager {
		return problemStep{Text: "Or ask an administrator to register " + name + " by hand in " + mcpSettingsPath + " → Clients → Register client, " + details, Code: code}
	}
	return problemStep{
		Text:  "Or register " + name + " by hand in",
		Link:  s.issuer(ctx) + "/settings/mcp?tab=clients",
		Label: mcpSettingsPath + " → Clients",
		After: " → Register client, " + details,
		Code:  code,
	}
}

func wantsHTML(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept"), ",") {
		mediaType, params, err := mime.ParseMediaType(part)
		if err != nil || mediaType != "text/html" {
			continue
		}
		q, err := strconv.ParseFloat(params["q"], 64)
		return err != nil || q > 0
	}
	return false
}

func writeProblem(w http.ResponseWriter, r *http.Request, p problem) {
	securityHeaders(w)
	w.Header().Set("Content-Security-Policy", consentCSP("'none'"))
	if !wantsHTML(r) {
		failOAuth(w, p.Status, p.Code, p.Description)
		return
	}
	w.WriteHeader(p.Status)
	_ = problemPage.Execute(w, p)
}

func refuse(w http.ResponseWriter, r *http.Request, err error, p problem) {
	if ue := (unavailableError{}); errors.As(err, &ue) {
		unavailable(w, ue)
		return
	}
	writeProblem(w, r, p)
}

func (s *Server) refuseClient(w http.ResponseWriter, r *http.Request, id string, manager bool, err error) {
	p := s.clientProblem(r.Context(), id, manager, err)
	if ue := (unavailableError{}); !errors.As(err, &ue) {
		s.log.Warn("MCP sign-in refused", "client_id", clean(id, capValue), "reason", p.Description)
	}
	refuse(w, r, err, p)
}

func failOAuth(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}
