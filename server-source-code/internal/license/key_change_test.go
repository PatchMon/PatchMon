package license

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

func TestOnlineLicenceAfterEncryptionKeyChange(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	registerEE(t)
	kr, priv := testKey(t)
	st := store.NewLicenseStore(d)
	ctx := hostctx.WithDB(context.Background(), d)
	id, err := st.InstallIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	doc := func() string {
		p := payload([]string{"core"}, 30)
		p.InstallID, p.Issued, p.NotBefore = id.InstallID, now.Add(-time.Hour), now.Add(-time.Hour)
		p.Expires, p.TermEnd = now.Add(30*24*time.Hour), now.Add(30*24*time.Hour)
		return signOnline(t, priv, p)
	}
	const licenceKey = "PMK1-ABCD-EFGH-IJKL-MNOP-QRST"

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/activate" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"activation_id": "act_2", "activation_token": "token-after-key-change",
			"licence": map[string]any{"token": doc()}, "refresh_after": now.Add(24 * time.Hour),
		})
	}))
	t.Cleanup(srv.Close)

	t.Setenv("AI_ENCRYPTION_KEY", "key-before-the-change-0123456789abcdef")
	oldEnc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	keyEnc, err := oldEnc.Encrypt(licenceKey)
	if err != nil {
		t.Fatal(err)
	}
	tokEnc, err := oldEnc.Encrypt("token-before-key-change")
	if err != nil {
		t.Fatal(err)
	}
	due := now.Add(-time.Minute)
	if err := st.StoreDocument(ctx, store.StoredDocument{Source: SourceOnline, Token: doc(), IssuedAt: now.Add(-time.Hour), ExpiresAt: now.Add(30 * 24 * time.Hour),
		LicenceKeyEnc: keyEnc, LicenceKeyHint: "QRST", ActivationID: "act_1", ActivationTokenEnc: tokEnc, NextRefreshAt: &due}); err != nil {
		t.Fatal(err)
	}

	t.Setenv("AI_ENCRYPTION_KEY", "key-after-the-change-0123456789abcdef")
	newEnc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, kr, nil, Config{ServerURL: srv.URL, Online: true, allowLocalHTTP: true, ProductVersion: "2.2.0"}, nil)
	svc.SetDeps(Deps{Enc: newEnc})

	if got := svc.verified(ctx, "").State; got != StateActive {
		t.Fatalf("stored licence after the key change: %s, want active", got)
	}
	var fe *FlowError
	if err := svc.Refresh(ctx); !errors.As(err, &fe) || fe.Code != "license_not_online" || fe.Status != http.StatusConflict {
		t.Fatalf("refresh with an unreadable stored key: %v, want 409 license_not_online", err)
	}
	svc.RefreshIfDue(ctx)
	if n := calls.Load(); n != 0 {
		t.Fatalf("the licence server was called %d times before the key was re-entered", n)
	}
	svc.EvictHost("")
	if got := svc.verified(ctx, "").State; got != StateActive {
		t.Fatalf("licence after the failed refresh: %s, want active", got)
	}

	if err := svc.Activate(ctx, "", licenceKey); err != nil {
		t.Fatalf("re-entering the licence key: %v", err)
	}
	after, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := newEnc.Decrypt(after.LicenceKeyEnc); err != nil || got != licenceKey {
		t.Errorf("stored licence key after re-entry decrypts to %q, %v", got, err)
	}
	if got, err := newEnc.Decrypt(after.ActivationTokenEnc); err != nil || got != "token-after-key-change" {
		t.Errorf("stored activation token after re-entry decrypts to %q, %v", got, err)
	}
	if after.ActivationID != "act_2" {
		t.Errorf("activation id after re-entry: %q", after.ActivationID)
	}
}
