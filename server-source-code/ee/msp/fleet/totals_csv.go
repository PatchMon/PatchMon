package fleet

import (
	"bytes"
	"context"
	"encoding/csv"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

const (
	unassignedText = "Not assigned to a client"
	byteOrderMark  = "\ufeff"
)

var csvHeader = []string{"client", "server", "licence", "hosts", "hosts_30_days", "outdated", "security_updates", "last_report"}

var formulaAfterSemicolon = regexp.MustCompile(`(;[\s"']*)([=+\-@])`)

// plainCell keeps a spreadsheet from running a name as a formula, also one that splits lines at semicolons.
func plainCell(s string) string {
	s = formulaAfterSemicolon.ReplaceAllString(s, "$1'$2")
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// billedFor gives the billed 30-day figure of a member with a provided licence, or false when it is not known.
type billedFor func(m db.ListFleetServersForCSVRow) (int32, bool)

func csvLine(client, server, licence string, r clientRow, lastReport time.Time) []string {
	n := func(v int32) string { return strconv.FormatInt(int64(v), 10) }
	return []string{plainCell(client), plainCell(server), licence, n(r.Hosts), n(r.Active30d), n(r.Outdated), n(r.Security), lastReport.UTC().Format(time.RFC3339)}
}

func writeCSV(ctx context.Context, d *database.DB, own ownServer, billed billedFor, now time.Time) ([]byte, error) {
	servers, err := d.Queries.ListFleetServersForCSV(ctx)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.WriteString(byteOrderMark)
	w := csv.NewWriter(&out)
	w.UseCRLF = true
	_ = w.Write(csvHeader)
	split := func(server, licence string, rows []clientRow, at time.Time) {
		for _, r := range rows {
			name := r.Label
			if name == "" {
				name = unassignedText
			}
			_ = w.Write(csvLine(name, server, licence, r, at))
		}
	}
	split(own.name, own.summary.Licence.Owner, own.rows, now)
	for _, r := range own.workspaces {
		n := func(v *int32) string {
			if v == nil {
				return ""
			}
			return strconv.FormatInt(int64(*v), 10)
		}
		at := ""
		if r.Hosts != nil {
			at = r.at.UTC().Format(time.RFC3339)
		}
		_ = w.Write([]string{plainCell(r.Label), plainCell(r.Address), own.summary.Licence.Owner, n(r.Hosts), n(r.Active30d), n(r.Outdated), n(r.Security), at})
	}
	for i := range servers {
		s := servers[i]
		servers[i].Labels = nil
		if s.Labels == nil {
			r := clientRow{Hosts: s.HostsTotal, Active30d: s.HostsActive30d, Outdated: s.HostsOutdated, Security: s.HostsSecurity}
			if s.LicenceOwner == ownerProvided {
				if n, ok := billed(s); ok {
					r.Active30d = n
				}
			}
			_ = w.Write(csvLine(s.Server, s.Server, s.LicenceOwner, r, s.LastReportAt.Time))
			continue
		}
		rows, err := storedRows(s.Labels)
		if err != nil {
			return nil, err
		}
		split(s.Server, s.LicenceOwner, rows, s.LastReportAt.Time)
	}
	w.Flush()
	return out.Bytes(), w.Error()
}

func billedFigures(ctx context.Context, d *database.DB) (billedFor, error) {
	licences, err := d.Queries.ListFleetLicences(ctx, nil)
	if err != nil {
		return nil, err
	}
	hosts := make(map[string]int32, len(licences))
	for _, l := range licences {
		if l.Hosts != nil {
			hosts[l.MembershipID] = *l.Hosts
		}
	}
	return func(m db.ListFleetServersForCSVRow) (int32, bool) {
		n, ok := hosts[m.MembershipID]
		return n, ok
	}, nil
}

func (a *api) clientsCSV(w http.ResponseWriter, r *http.Request) {
	ctx, d, now := r.Context(), a.db(r), a.m.now()
	own, err := a.own(ctx, d)
	var billed billedFor
	if err == nil {
		billed, err = billedFigures(ctx, d)
	}
	var file []byte
	if err == nil {
		file, err = writeCSV(ctx, d, own, billed, now)
	}
	if err != nil {
		a.unavailable(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="patchmon-fleet-`+now.UTC().Format(time.DateOnly)+`.csv"`)
	h.Set("Content-Length", strconv.Itoa(len(file)))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(file)
}
