package mcpserver

import (
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/ory/fosite"
)

type Client struct {
	ID           string   `json:"client_id"`
	Name         string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
}

type Config struct {
	Issuer              string
	Secret              []byte
	Clients             []Client
	CIMDTrustedPrefixes []string
}

func (c Config) validate() error {
	if !validURL(c.Issuer, false) || strings.HasSuffix(c.Issuer, "/") {
		return errors.New("MCP issuer must be an HTTPS origin (HTTP loopback is allowed for development), without a trailing slash")
	}
	if len(c.Secret) < 32 {
		return errors.New("MCP secret must contain at least 32 bytes")
	}
	seen := map[string]bool{}
	for _, client := range c.Clients {
		if client.ID == "" || client.Name == "" || seen[client.ID] || len(client.RedirectURIs) == 0 {
			return errors.New("MCP clients require unique IDs, names and redirect URIs")
		}
		if isMetadataClientID(client.ID) {
			return errors.New("MCP client IDs must not be HTTPS URLs; those are resolved from client metadata documents")
		}
		seen[client.ID] = true
		for _, uri := range client.RedirectURIs {
			if !validURL(uri, true) {
				return errors.New("invalid MCP client redirect URI")
			}
		}
	}
	for _, prefix := range c.CIMDTrustedPrefixes {
		if !validMetadataPrefix(prefix) {
			return errors.New("MCP_CIMD_TRUSTED_PREFIXES must be a comma-separated list of https:// client ID URLs, or URL prefixes ending in /, with a lower-case host")
		}
	}
	return nil
}

func validHostname(host string) bool {
	if host == "" || len(host) > 253 || host != strings.ToLower(host) || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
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
	return u.Scheme == "https" || (u.Scheme == "http" && isLoopbackHost(u.Hostname()))
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func isLoopbackRedirect(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "http" && isLoopbackHost(u.Hostname())
}

func ParseConfig(issuer, secret, clients, cimdTrustedPrefixes string) (Config, error) {
	c := Config{Issuer: issuer, Secret: []byte(secret)}
	for _, prefix := range strings.Split(cimdTrustedPrefixes, ",") {
		if prefix = strings.TrimSpace(prefix); prefix != "" {
			c.CIMDTrustedPrefixes = append(c.CIMDTrustedPrefixes, prefix)
		}
	}
	if clients == "" {
		clients = "[]"
	}
	if err := json.Unmarshal([]byte(clients), &c.Clients); err != nil {
		return c, errors.New("MCP_CLIENTS must be a JSON array of registered clients")
	}
	return c, c.validate()
}

func (c Config) client(id, resource string) (*fosite.DefaultClient, error) {
	for _, client := range c.Clients {
		if client.ID == id {
			return &fosite.DefaultClient{ID: id, Public: true, RedirectURIs: client.RedirectURIs, GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"}, Scopes: scopes, Audience: []string{resource}}, nil
		}
	}
	return nil, fosite.ErrNotFound
}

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
	if err != nil || want.Scheme != "http" || got.Scheme != "http" || want.Hostname() != got.Hostname() || !isLoopbackHost(got.Hostname()) {
		return false
	}
	got.Host = want.Host
	return got.String() == registered
}
