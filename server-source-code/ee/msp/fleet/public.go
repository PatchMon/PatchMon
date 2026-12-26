package fleet

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/go-chi/chi/v5"
)

// refusalFloor hides how far a refused request got. No database connection is held while it waits.
const refusalFloor = 300 * time.Millisecond

func (a *api) publicRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(a.refuseUnserved)
		r.Post(lookupPath, a.public(smallBodyLimit, "address-links", linksPerAddress, a.serveLookup))
		r.Post(joinPath, a.public(smallBodyLimit, "address-links", linksPerAddress, a.serveJoin))
		r.Post(reportPath, a.public(reportBodyLimit, "address-reports", reportsPerAddress, a.serveReport))
		r.Post(leavePath, a.public(smallBodyLimit, "address-links", linksPerAddress, a.serveLeave))
	})
}

func (a *api) refuseUnserved(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.m.available(a.d.MultiContext) || hostctx.KindOf(r.Context()) == hostctx.KindWorkspace {
			fleetUnavailable(w)
			return
		}
		if !a.serves(r.Context()) {
			refuse(w, r, time.Now())
			return
		}
		next.ServeHTTP(w, r)
	})
}

func refuse(w http.ResponseWriter, r *http.Request, started time.Time) {
	waitUntil(r.Context(), started.Add(refusalFloor))
	writeError(w, http.StatusForbidden, codeRefusedByHome, "Request refused")
}

func (a *api) public(bodyLimit int64, bucket string, perAddress int64, serve func(r *http.Request, body []byte) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		w.Header().Set("Cache-Control", "no-store")
		out, err := any(nil), a.count(r.Context(), bucket, addressKey(r), perAddress)
		if err == nil {
			// Read before anything is decided: with "Expect: 100-continue" the caller sees whether the body was wanted.
			r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
			body, readErr := jsonlimit.ReadAll(r)
			if err = errRefused; readErr == nil {
				out, err = serve(r, body)
			}
		}
		if busy, ok := errors.AsType[*tooManyError](err); ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(busy.after/time.Second)+1))
			writeError(w, http.StatusTooManyRequests, failBusy, "Too many requests. Try again later.")
			return
		}
		switch {
		case err == nil:
			handler.JSON(w, http.StatusOK, out)
		case errors.Is(err, errRefused):
			refuse(w, r, started)
		default:
			a.unavailable(w, r, err)
		}
	}
}

// moduleActive keeps an unreadable licence apart from a missing one, because a refusal makes a member give up its code for good.
func (a *api) moduleActive(ctx context.Context) error {
	state, err := a.d.License.HasStrict(ctx, Module)
	if err != nil {
		return err
	}
	if state != license.ModuleActive {
		return errRefused
	}
	return nil
}

func waitUntil(ctx context.Context, t time.Time) {
	timer := time.NewTimer(time.Until(t))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

func readRequest(body []byte, v any) error {
	if decodePeer(bytes.NewReader(body), v) != nil {
		return errRefused
	}
	return nil
}

func bearerToken(r *http.Request) string {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token
}

func (a *api) serveLookup(r *http.Request, body []byte) (any, error) {
	ctx, d := r.Context(), a.db(r)
	var req lookupRequest
	if err := errors.Join(readRequest(body, &req), a.moduleActive(ctx)); err != nil {
		return nil, err
	}
	c, err := findCode(ctx, d.Queries, req.Secret)
	if err != nil {
		return nil, err
	}
	if err := a.countCode(ctx, c.ID); err != nil {
		return nil, err
	}
	if err := mayLookUp(ctx, d, c, req, a.m.now()); err != nil {
		return nil, err
	}
	return lookupAnswer{Name: a.homeName(ctx), ConfirmsItself: c.ConfirmsItself, LicenceIncluded: c.LicenceIncluded, ExpiresAt: c.ExpiresAt.Time.UTC()}, nil
}

func (a *api) serveJoin(r *http.Request, body []byte) (any, error) {
	ctx, d := r.Context(), a.db(r)
	var req joinRequest
	if err := errors.Join(readRequest(body, &req), a.moduleActive(ctx)); err != nil {
		return nil, err
	}
	if !req.valid() {
		return nil, errRefused
	}
	c, err := findCode(ctx, d.Queries, req.Secret)
	if err != nil {
		return nil, err
	}
	if err := a.countCode(ctx, c.ID); err != nil {
		return nil, err
	}
	own, err := a.d.License.InstallID(ctx)
	if err != nil {
		return nil, err
	}
	m, err := acceptJoin(ctx, d, c, req, own, whoIs(r), a.m.now())
	if err != nil {
		return nil, err
	}
	a.syncSoon(ctx)
	every := reportEvery
	if m.LicenceIncluded {
		every = minReportEvery
	}
	return joinAnswer{MembershipID: m.ID, Name: a.homeName(ctx), ReportInterval: seconds(every), LicenceIncluded: m.LicenceIncluded}, nil
}

func seconds(d time.Duration) int { return int(d / time.Second) }

func (a *api) serveReport(r *http.Request, body []byte) (any, error) {
	ctx, d, token := r.Context(), a.db(r), bearerToken(r)
	var req reportRequest
	if err := errors.Join(readRequest(body, &req), a.moduleActive(ctx)); err != nil {
		return nil, err
	}
	if !req.valid() {
		return nil, errRefused
	}
	id, err := findMember(ctx, d.Queries, token)
	if err != nil {
		return nil, err
	}
	if err := a.countMember(ctx, id, "reports", reportsPerContext); err != nil {
		return nil, err
	}
	outcome, claim, every, err := acceptReport(ctx, d, token, req, whoIs(r), a.m.now())
	if err != nil {
		return nil, err
	}
	if outcome == reportRemoved {
		return reportAnswer{Removed: true}, nil
	}
	a.syncSoon(ctx)
	return reportAnswer{ReportInterval: seconds(every), Claim: claim}, nil
}

func (a *api) serveLeave(r *http.Request, body []byte) (any, error) {
	ctx, d, token := r.Context(), a.db(r), bearerToken(r)
	if err := readRequest(body, &struct{}{}); err != nil {
		return nil, err
	}
	id, err := findMember(ctx, d.Queries, token)
	if err != nil {
		return nil, err
	}
	if err := a.countMember(ctx, id, "links", linksPerContext); err != nil {
		return nil, err
	}
	if err := acceptLeave(ctx, d, token, whoIs(r), a.m.now()); err != nil {
		return nil, err
	}
	a.syncSoon(ctx)
	return struct{}{}, nil
}
