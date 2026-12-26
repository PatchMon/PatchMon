package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

type clientsHook struct{ clientscope.Hook }

func (clientsHook) HasClients(ctx context.Context, query clientscope.QueryRow) (has bool, err error) {
	return has, query(ctx, `SELECT EXISTS (SELECT 1 FROM msp_clients)`).Scan(&has)
}

func TestAccountsPeopleMakeThemselvesOnAServerWithClients(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.account(account{name: "boss", role: "superadmin"})
	before := clientscope.Installed()
	clientscope.Install(clientsHook{})
	t.Cleanup(func() { clientscope.Install(before) })
	ways := map[string]func(b *browser, tag string){
		"sign-up": func(b *browser, tag string) {
			b.do(http.MethodPost, "/api/v1/auth/signup", map[string]any{"firstName": "A", "lastName": "B", "username": "up" + tag, "email": "up" + tag + "@example.test", "password": pathsPassword})
		},
		"Discord": func(b *browser, tag string) { b.discord("9"+tag, "discord"+tag+"@example.test") },
		"SSO":     func(b *browser, tag string) { b.sso("sub-"+tag, "sso"+tag+"@example.test") },
	}
	mails := map[string]string{"sign-up": "up", "Discord": "discord", "SSO": "sso"}
	for _, step := range []struct {
		tag, role string
		status    int
	}{{"1", "user", http.StatusOK}, {"2", models.RoleMSPClient, http.StatusForbidden}} {
		if step.tag == "2" {
			r.exec(`INSERT INTO msp_clients (id, name) VALUES ('c', 'Acme')`)
		}
		for way, create := range ways {
			b := r.browser("d-" + mails[way] + step.tag)
			create(b, step.tag)
			mail := mails[way] + step.tag + "@example.test"
			if got := r.value(`SELECT role FROM users WHERE email = $1`, mail); got != step.role {
				t.Errorf("%s, step %s: role %q, want %q", way, step.tag, got, step.role)
			}
			if way == "sign-up" {
				b.login("up"+step.tag, pathsPassword)
			}
			if rec := b.do(http.MethodGet, "/api/v1/hosts", nil); rec.Code != step.status {
				t.Errorf("%s, step %s: hosts answered %d %s, want %d", way, step.tag, rec.Code, strings.TrimSpace(rec.Body.String()), step.status)
			}
		}
	}
}
