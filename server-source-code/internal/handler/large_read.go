package handler

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// What an answer takes in memory while it is built: for each byte of JSON from the database, for each row, and for each byte of output,
// which can take six bytes in JSON.
const (
	freeRead        = 1 << 20
	usualRead       = 8 << 20
	readJSONCopies  = 4
	readListRow     = 1800
	readPackageRow  = 2000
	readTextBytes   = 5
	readDockerItem  = 3000
	readDockerRow   = 8000
	readAlertRow    = 6000
	readHostRow     = 6000
	readActivityRow = 16000
	readOutputBytes = 14
)

// readLane is the memory for answers that hold a large host, patch run or list of packages, and usualReadLane for those of up to usualRead,
// which must not wait behind the large ones. The wait ends before the browser gives up after 10 seconds.
var readLane, usualReadLane = newReadLane(4 * memoryUnit()), newReadLane(4 * memoryUnit())

func newReadLane(limit int64) *bodyBudget {
	b := newBodyBudget(limit)
	b.wait, b.slow = 6*time.Second, 3*time.Second
	return b
}

type readPlace struct {
	w    http.ResponseWriter
	lane *bodyBudget
	key  string
	done func()
}

// placeToRead waits until there is memory for an answer that takes size bytes, or answers 503 and returns nil. The caller always calls done.
// An answer whose size is unknown, because sizeErr is set, takes the largest place.
func placeToRead(w http.ResponseWriter, r *http.Request, size int64, sizeErr error) *readPlace {
	if sizeErr != nil {
		slog.Warn("size of a large answer unknown, taking the largest place", "path", middleware.LogPath(r), "error", sizeErr)
		size = readLane.limit
	}
	p := &readPlace{w: w, lane: readLane, key: hostctx.TenantHostKey(r.Context()), done: func() {}}
	if size <= freeRead {
		return p
	}
	if size <= usualRead {
		p.lane = usualReadLane
	}
	release, err := waitForMemory(r, p.lane, size)
	if err != nil {
		refusedBody(w, jsonlimit.Busy(r))
		return nil
	}
	p.done = release
	return p
}

// send calls write, and ends it when the client takes the answer slowly while others wait for the place.
func (p *readPlace) send(write func()) {
	conn := http.NewResponseController(p.w)
	stop := p.lane.giveWay(p.key, p.lane.slow, func() { _ = conn.SetWriteDeadline(time.Now()) })
	defer func() {
		if stop() {
			_ = conn.SetWriteDeadline(time.Time{})
		}
	}()
	write()
}

func (p *readPlace) json(v any) { p.send(func() { JSON(p.w, http.StatusOK, v) }) }

// ReadPlace is a place for an answer that a module builds.
type ReadPlace struct{ p *readPlace }

// PlaceToRead is placeToRead for a module.
func PlaceToRead(w http.ResponseWriter, r *http.Request, size int64, sizeErr error) *ReadPlace {
	if p := placeToRead(w, r, size, sizeErr); p != nil {
		return &ReadPlace{p}
	}
	return nil
}

// JSON answers with v.
func (p *ReadPlace) JSON(v any) { p.p.json(v) }

// Done gives the place back.
func (p *ReadPlace) Done() { p.p.done() }

// placeForHost is placeToRead for a host with its inventory.
func placeForHost(w http.ResponseWriter, r *http.Request, hosts *store.HostsStore, id string) *readPlace {
	n, err := hosts.ReadSize(r.Context(), id)
	return placeToRead(w, r, readJSONCopies*n.InventoryBytes, err)
}

// placeForRows is placeToRead for the rows that query selects.
func placeForRows(w http.ResponseWriter, r *http.Request, d database.DBProvider, query string, args ...any) *readPlace {
	var rows, text int64
	err := d.DB(r.Context()).RawQueryRow(r.Context(), `SELECT COUNT(*), COALESCE(SUM(octet_length(t::text)), 0)::bigint FROM (`+query+`) t`, args...).Scan(&rows, &text)
	return placeToRead(w, r, readListRow*rows+readTextBytes*text, err)
}

func placeForRun(w http.ResponseWriter, r *http.Request, runs *store.PatchRunsStore, id string) *readPlace {
	ctx := r.Context()
	if normal := clientscope.Normal(ctx); normal != nil {
		// A client's own connection hides the output. Only for a run that it shows may the size be read elsewhere.
		if run, err := runs.GetByID(ctx, id); err != nil || run == nil {
			return placeToRead(w, r, 0, nil)
		}
		ctx = hostctx.WithDB(ctx, normal)
	}
	n, err := runs.OutputSize(ctx, id)
	return placeToRead(w, r, readOutputBytes*n, err)
}

// maxStoredEntries is how many entries fields=id,name shows.
const maxStoredEntries = 1000

// placeForStored is placeToRead for all entries of a list with a limit. More than that can be there from before the limit: what no place is large
// enough for is refused. With fields=id,name it answers itself, however large the list is, and returns nil.
func placeForStored(w http.ResponseWriter, r *http.Request, d database.DBProvider, l store.BoundedList) *readPlace {
	short := func(limit int) []store.StoredEntry {
		entries, err := l.Largest(r.Context(), d.DB(r.Context()), limit)
		if err != nil {
			slog.Error("could not read the short form of a list", "list", l.Name(), "error", err)
			return nil
		}
		return entries
	}
	if r.URL.Query().Get("fields") == "id,name" {
		entries := short(maxStoredEntries)
		if entries == nil {
			Error(w, http.StatusInternalServerError, "Failed to list the "+l.Name())
			return nil
		}
		JSON(w, http.StatusOK, entries)
		return nil
	}
	rows, bytes, err := l.Size(r.Context(), d.DB(r.Context()))
	if most := max(17<<20, readLane.limit/4); bytes > most {
		JSON(w, http.StatusRequestEntityTooLarge, map[string]any{
			"error": fmt.Sprintf("There is too much to show: your %s have %d MB of settings, and this server can show %d MB. Delete the largest ones, or give the server more memory",
				l.Name(), bytes>>20, most>>20),
			"code": "list_too_large", "largest": short(5),
		})
		return nil
	}
	return placeToRead(w, r, readListRow*rows+readTextBytes*bytes, err)
}

// writeNoRoom answers a refused entry of a list with a limit.
func writeNoRoom(w http.ResponseWriter, err error) bool {
	var full *store.NoRoomError
	if !errors.As(err, &full) {
		return false
	}
	Error(w, http.StatusConflict, full.Error())
	return true
}
