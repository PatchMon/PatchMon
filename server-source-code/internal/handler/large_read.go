package handler

import (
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

const (
	// maxStoredList is what all entries of one kind may have together. They are listed at once, so more would take the memory of the server.
	maxStoredList = 8 << 20
	// normalEdit is how much longer an entry may always get, however much there is already.
	normalEdit = 64 << 10
)

// storedText is what a row of a list with short texts counts beside them.
const storedText = 200

// noRoom answers 409 when others, the bytes that query counts, and added are more than maxStoredList. A new entry has nothing before.
func noRoom(w http.ResponseWriter, r *http.Request, d database.DBProvider, what string, before, added int, query string, args ...any) bool {
	if before > 0 && added <= before+normalEdit {
		return false
	}
	var others int64
	if err := d.DB(r.Context()).RawQueryRow(r.Context(), query, args...).Scan(&others); err != nil {
		slog.Error("size of a stored list unknown", "what", what, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to check the size of all "+what)
		return true
	}
	if others+int64(added) <= maxStoredList {
		return false
	}
	Error(w, http.StatusConflict, "All "+what+" together can have 8 MB. Delete one, or make this one shorter")
	return true
}
