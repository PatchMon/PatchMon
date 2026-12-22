package accountlinktest

import (
	"encoding/json"
	"fmt"
	"net/http"
)

const portalLinksPath = "/portal-links"

// portalLinks answers POST /portal-links as the client portal does. Every address is another one.
type portalLinks struct {
	asked   []map[string]string
	address string
}

func (l *portalLinks) note(path string, body map[string]string) {
	if path == portalLinksPath {
		l.asked = append(l.asked, body)
	}
}

func (l *portalLinks) answer(w http.ResponseWriter, origin string) {
	address := l.address
	if address == "" {
		address = fmt.Sprintf("%s/patchmon/link/open#pmlo1_%043d", origin, len(l.asked))
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"url": address, "expires_in": 120})
}

// SetLinkAddress makes every signed-in link this address; empty gives real ones again.
func (p *Portal) SetLinkAddress(v string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.links.address = v
}

// LinksAsked lists the bodies of POST /portal-links.
func (p *Portal) LinksAsked() []map[string]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]map[string]string(nil), p.links.asked...)
}
