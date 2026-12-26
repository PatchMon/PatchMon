package fleet

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/go-chi/chi/v5"
)

// refusalFloor hides how far a refused request got. No database connection is held while it waits.
const refusalFloor = 300 * time.Millisecond

const limitWindow = 10 * time.Minute

func (a *api) publicRoutes(r chi.Router) {
	// The address limit comes first, so one address cannot use up the context's allowance.
	link := chi.Chain(
		a.refuseUnserved,
		middleware.RateLimitFixed(a.d.Redis, "fleet-link", 300, limitWindow),
		middleware.RateLimitPerContext(a.d.Redis, "fleet-link", 3000, limitWindow),
	)
	reports := chi.Chain(
		a.refuseUnserved,
		middleware.RateLimitFixed(a.d.Redis, "fleet-report", 3000, limitWindow),
		middleware.RateLimitByKey(a.d.Redis, "fleet-report", 60, limitWindow, func(r *http.Request) string { return hashToken(hashToken(bearerToken(r)))[:32] }),
		middleware.RateLimitPerContext(a.d.Redis, "fleet-report", 30000, limitWindow),
	)
	r.With(link...).Post(lookupPath, a.public(smallBodyLimit, true, a.serveLookup))
	r.With(link...).Post(joinPath, a.public(smallBodyLimit, true, a.serveJoin))
	r.With(reports...).Post(reportPath, a.public(reportBodyLimit, true, a.serveReport))
	r.With(link...).Post(leavePath, a.public(smallBodyLimit, false, a.serveLeave))
}

func (a *api) refuseUnserved(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.m.available(a.d.MultiContext) {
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

func (a *api) public(limit int64, needsModule bool, serve func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		out, err := any(nil), errRefused
		if !needsModule || (a.d.License != nil && a.d.License.Has(r.Context(), Module) == license.ModuleActive) {
			out, err = serve(r)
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

func waitUntil(ctx context.Context, t time.Time) {
	timer := time.NewTimer(time.Until(t))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

func readRequest(r *http.Request, v any) error {
	if decodePeer(r.Body, v) != nil {
		return errRefused
	}
	return nil
}

func bearerToken(r *http.Request) string {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token
}

func (a *api) serveLookup(r *http.Request) (any, error) {
	var req lookupRequest
	if err := readRequest(r, &req); err != nil {
		return nil, err
	}
	c, err := lookupCode(r.Context(), a.db(r), req, a.m.now())
	if err != nil {
		return nil, err
	}
	client, err := a.db(r).Queries.GetFleetClient(r.Context(), c.ClientID)
	if err != nil {
		return nil, err
	}
	return lookupAnswer{Name: a.homeName(r.Context()), ConfirmsItself: c.ConfirmsItself, LicenceIncluded: client.ProvideLicence, ExpiresAt: c.ExpiresAt.Time.UTC()}, nil
}

func (a *api) serveJoin(r *http.Request) (any, error) {
	var req joinRequest
	if err := readRequest(r, &req); err != nil {
		return nil, err
	}
	own, err := a.d.License.InstallID(r.Context())
	if err != nil {
		return nil, err
	}
	m, client, err := acceptJoin(r.Context(), a.db(r), req, own, whoIs(r), a.m.now())
	if err != nil {
		return nil, err
	}
	a.syncSoon(r.Context())
	every := reportEvery
	if client.ProvideLicence {
		every = minReportEvery
	}
	return joinAnswer{MembershipID: m.ID, Name: a.homeName(r.Context()), ReportInterval: seconds(every), LicenceIncluded: client.ProvideLicence}, nil
}

func seconds(d time.Duration) int { return int(d / time.Second) }

func (a *api) serveReport(r *http.Request) (any, error) {
	var req reportRequest
	if err := readRequest(r, &req); err != nil {
		return nil, err
	}
	outcome, claim, every, err := acceptReport(r.Context(), a.db(r), bearerToken(r), req, whoIs(r), a.m.now())
	if err != nil {
		return nil, err
	}
	if outcome == reportRemoved {
		return reportAnswer{Removed: true}, nil
	}
	a.syncSoon(r.Context())
	return reportAnswer{ReportInterval: seconds(every), Claim: claim}, nil
}

func (a *api) serveLeave(r *http.Request) (any, error) {
	var req struct{}
	if err := readRequest(r, &req); err != nil {
		return nil, err
	}
	if err := acceptLeave(r.Context(), a.db(r), bearerToken(r), whoIs(r), a.m.now()); err != nil {
		return nil, err
	}
	a.syncSoon(r.Context())
	return struct{}{}, nil
}
