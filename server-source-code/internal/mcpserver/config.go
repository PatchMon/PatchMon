package mcpserver

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/ory/fosite"
)

// Client is an operator-registered public client. Redirects match exactly,
// except for the port of HTTP loopback IP callbacks (RFC 8252 section 7.3).
type Client struct {
	ID           string   `json:"client_id"`
	Name         string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
}

type Config struct {
	Issuer  string
	Secret  []byte
	Clients []Client
}

func (c Config) validate() error {
	if !validURL(c.Issuer, false) || strings.HasSuffix(c.Issuer, "/") {
		return errors.New("MCP issuer must be an HTTPS origin (HTTP loopback is allowed for development), without a trailing slash")
	}
	if len(c.Secret) < 32 {
		return errors.New("MCP secret must contain at least 32 bytes")
	}
	seen := map[string]bool{}
	if len(c.Clients) == 0 {
		return errors.New("at least one MCP client must be registered")
	}
	for _, client := range c.Clients {
		if client.ID == "" || client.Name == "" || seen[client.ID] || len(client.RedirectURIs) == 0 {
			return errors.New("MCP clients require unique IDs, names and redirect URIs")
		}
		seen[client.ID] = true
		for _, uri := range client.RedirectURIs {
			if !validURL(uri, true) {
				return errors.New("invalid MCP client redirect URI")
			}
		}
	}
	return nil
}

func validURL(raw string, callback bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Contains(raw, "#") || u.RawQuery != "" || u.ForceQuery {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return false
	}
	if !callback && u.Path != "" {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "[::1]" || u.Hostname() == "::1" || u.Hostname() == "localhost"))
}

func ParseConfig(issuer, secret, clients string) (Config, error) {
	c := Config{Issuer: issuer, Secret: []byte(secret)}
	if err := json.Unmarshal([]byte(clients), &c.Clients); err != nil {
		return c, errors.New("MCP_CLIENTS must be a JSON array of registered clients")
	}
	return c, c.validate()
}

func (c Config) client(id, resource string) (*fosite.DefaultClient, error) {
	for _, client := range c.Clients {
		if client.ID == id {
			return &fosite.DefaultClient{ID: id, Public: true, RedirectURIs: client.RedirectURIs, GrantTypes: []string{"authorization_code"}, ResponseTypes: []string{"code"}, Scopes: scopes, Audience: []string{resource}}, nil
		}
	}
	return nil, fosite.ErrNotFound
}

// redirectMatches permits only a loopback IP port to differ. Preserve raw path
// encoding and all other URI components; never broaden an HTTPS registration
// to HTTP or a registered IP literal to localhost.
func redirectMatches(registered, requested string) bool {
	if !validURL(requested, true) {
		return false
	}
	if registered == requested {
		return true
	}
	want, err := url.Parse(registered)
	if err != nil {
		return false
	}
	got, err := url.Parse(requested)
	if err != nil || want.Scheme != "http" || got.Scheme != "http" || want.Hostname() != got.Hostname() {
		return false
	}
	if got.Hostname() != "127.0.0.1" && got.Hostname() != "::1" {
		return false
	}
	got.Host = want.Host
	return got.String() == registered
}
