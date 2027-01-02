package license

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServiceUnavailableIsNotARefusal(t *testing.T) {
	unavailable := &serverError{Status: http.StatusServiceUnavailable, Code: "service_unavailable"}
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"any flow", mapServerError(unavailable), http.StatusServiceUnavailable, "license_service_unavailable"},
		{"trial start", mapTrialError(unavailable), http.StatusServiceUnavailable, "trial_service_unavailable"},
		{"trial start, other refusal", mapTrialError(&serverError{Status: http.StatusConflict, Code: "trial_unavailable"}), http.StatusConflict, "trial_unavailable"},
		{"unknown code", mapServerError(&serverError{Status: http.StatusBadRequest, Code: "validation_failed"}), http.StatusBadGateway, "license_server_error"},
		{"unreachable", mapTrialError(errUnreachable), http.StatusBadGateway, "license_server_unreachable"},
	}
	for _, c := range cases {
		var fe *FlowError
		if !errors.As(c.err, &fe) || fe.Status != c.status || fe.Code != c.code {
			t.Errorf("%s: got %#v, want %d %s", c.name, c.err, c.status, c.code)
		}
	}
}

func TestTrialsSwitchedOffReachTheUserAsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"code":"service_unavailable","detail":"Trials are not enabled on this service."}`))
	}))
	defer srv.Close()
	c := newClient(Config{ServerURL: srv.URL, Online: true, allowLocalHTTP: true})
	_, err := c.startTrial(context.Background(), "admin@example.com", installDescriptor{})
	var fe *FlowError
	if !errors.As(mapTrialError(err), &fe) || fe.Status != http.StatusServiceUnavailable || fe.Code != "trial_service_unavailable" {
		t.Fatalf("got %#v from %v", mapTrialError(err), err)
	}
	_, err = c.verifyTrial(context.Background(), "tr_1", "123456", "install")
	if !errors.As(mapTrialError(err), &fe) || fe.Code != "trial_service_unavailable" {
		t.Fatalf("verify: got %#v from %v", mapTrialError(err), err)
	}
}
