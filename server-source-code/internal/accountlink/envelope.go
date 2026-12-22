package accountlink

import (
	"encoding/json"
	"errors"

	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const envelopeVersion = 1

const (
	kindClientSecret = "client_secret"
	kindAccess       = "access"
	kindRefresh      = "refresh"
	kindBilling      = "billing"
	kindCover        = "cover"
	kindTickets      = "tickets"
	kindBrowser      = "browser"

	rowServer = "server"
)

var errEnvelope = errors.New("account link: stored value cannot be read")

// The process has one encryption key for every context, so the envelope is what ties a value to its context and row.
type envelope struct {
	Version int    `json:"v"`
	Install string `json:"install"`
	Row     string `json:"row"`
	Kind    string `json:"kind"`
	Secret  string `json:"secret"`
}

func userRow(userID string) string   { return "user:" + userID }
func grantRow(grantID string) string { return "grant:" + grantID }

func seal(enc *util.Encryption, install, row, kind, secret string) (string, error) {
	if enc == nil || install == "" || secret == "" {
		return "", errors.New("account link: value cannot be encrypted")
	}
	b, err := json.Marshal(envelope{Version: envelopeVersion, Install: install, Row: row, Kind: kind, Secret: secret})
	if err != nil {
		return "", err
	}
	return enc.Encrypt(string(b))
}

func unseal(enc *util.Encryption, install, row, kind, stored string) (string, error) {
	if enc == nil || install == "" || stored == "" {
		return "", errEnvelope
	}
	plain, err := enc.Decrypt(stored)
	if err != nil {
		return "", errEnvelope
	}
	var e envelope
	if json.Unmarshal([]byte(plain), &e) != nil || e.Version != envelopeVersion || e.Install != install || e.Row != row || e.Kind != kind || e.Secret == "" {
		return "", errEnvelope
	}
	return e.Secret, nil
}
