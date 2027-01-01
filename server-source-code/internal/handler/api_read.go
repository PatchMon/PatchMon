package handler

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	apiPageDefault = 50
	apiPageMax     = 200
	apiOffsetMax   = 1_000_000
)

// APIAnswer answers the reads of the scoped API.
type APIAnswer struct{ DB database.DBProvider }

func apiPage(w http.ResponseWriter, r *http.Request) (page, limit int, ok bool) {
	page, limit = 1, apiPageDefault
	for name, to := range map[string]*int{"page": &page, "limit": &limit} {
		v := r.URL.Query().Get(name)
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > apiOffsetMax {
			Error(w, http.StatusBadRequest, "Invalid value for "+name)
			return 0, 0, false
		}
		*to = n
	}
	limit = min(limit, apiPageMax)
	if (page-1)*limit > apiOffsetMax {
		Error(w, http.StatusBadRequest, "Invalid value for page")
		return 0, 0, false
	}
	return page, limit, true
}

func (a APIAnswer) place(w http.ResponseWriter, r *http.Request, q *store.APIQuery, page, limit int) *readPlace {
	rows, text, err := q.Size(r.Context(), a.DB.DB(r.Context()), page, limit)
	return placeToRead(w, r, readListRow*rows+readTextBytes*text, err)
}

// List answers with a page of rows under key, and with the total.
func (a APIAnswer) List(w http.ResponseWriter, r *http.Request, key string, q *store.APIQuery) {
	page, limit, ok := apiPage(w, r)
	if !ok || a.refused(w, r, q.Err()) {
		return
	}
	place := a.place(w, r, q, page, limit)
	if place == nil {
		return
	}
	defer place.done()
	items, total, err := q.Page(r.Context(), a.DB.DB(r.Context()), page, limit)
	if a.refused(w, r, err) {
		return
	}
	place.json(map[string]any{key: items, "pagination": map[string]any{
		"page": page, "limit": limit, "total": total, "pages": max(1, (total+int64(limit)-1)/int64(limit)),
	}})
}

// One answers with the only row, or with 404 and missing. more may add to the row.
func (a APIAnswer) One(w http.ResponseWriter, r *http.Request, missing string, q *store.APIQuery, more func(row map[string]any) error) {
	place := a.place(w, r, q, 1, 0)
	if place == nil {
		return
	}
	defer place.done()
	rows, err := q.All(r.Context(), a.DB.DB(r.Context()))
	if a.refused(w, r, err) {
		return
	}
	if len(rows) == 0 {
		Error(w, http.StatusNotFound, missing)
		return
	}
	if more != nil && a.refused(w, r, more(rows[0])) {
		return
	}
	place.json(rows[0])
}

// Rows reads all rows of q for a part of an answer.
func (a APIAnswer) Rows(r *http.Request, q *store.APIQuery) ([]map[string]any, error) {
	return q.All(r.Context(), a.DB.DB(r.Context()))
}

// Missing answers with 404 and missing when q has no row.
func (a APIAnswer) Missing(w http.ResponseWriter, r *http.Request, missing string, q *store.APIQuery) bool {
	rows, err := a.Rows(r, q)
	if a.refused(w, r, err) {
		return true
	}
	if len(rows) == 0 {
		Error(w, http.StatusNotFound, missing)
		return true
	}
	return false
}

func (a APIAnswer) refused(w http.ResponseWriter, r *http.Request, err error) bool {
	var param store.APIParamError
	switch {
	case err == nil:
		return false
	case errors.As(err, &param):
		Error(w, http.StatusBadRequest, param.Error())
	case errors.Is(err, store.ErrAPINotLimited):
		slog.Error("scoped api: a read is not kept to the credential's host groups", "path", middleware.LogPath(r))
		JSON(w, http.StatusForbidden, map[string]string{"error": "Access denied", "message": "This API key is limited to host groups and cannot be used for this"})
	default:
		slog.Error("scoped api: read failed", "path", middleware.LogPath(r), "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load the data")
	}
	return true
}
