package accountlink

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const eventServerMoved = "account_link_server_moved"

var errNotMoved = errors.New("the stored cluster id changed meanwhile")

// moved tells this context that its database now lives on another cluster: the old link and everything held for it go, unsent.
func (s *Service) moved(ctx context.Context, from string) error {
	unlock, err := s.lock(ctx, keyLockServer)
	if err != nil {
		return errors.New("the server lock is busy or Redis cannot be reached")
	}
	defer unlock()
	current := s.licence.ClusterIdentifier(ctx)
	if current == "" {
		return errors.New("the current cluster id cannot be read")
	}
	ok, err := s.store.MoveCluster(ctx, from, current, store.AuditEntry{Event: eventServerMoved, Success: true, Metadata: map[string]any{"from": from, "to": current}})
	if err != nil {
		return err
	}
	if !ok {
		return errNotMoved
	}
	if rdb := s.rdb(ctx); rdb != nil {
		for _, key := range []string{keyRegister, keyReregister, keyProve} {
			rdb.Del(ctx, hostctx.TenantKey(ctx, key))
		}
	}
	return nil
}

// Move is a run of "account-link moved".
type Move struct {
	Links *Service
	// Hosts lists every context of the region.
	Hosts []string
	// Enter returns ctx for one context without writing anything to it, and a function that leaves it.
	Enter func(ctx context.Context, host string) (context.Context, func(), error)
	// InstallID reads the context's install id without creating one.
	InstallID func(ctx context.Context) (string, error)
	Out       io.Writer

	// Only is the one context to handle; empty means all.
	Only  string
	From  string
	Apply bool
}

const moveContextLimit = 30 * time.Second

type moveRow struct {
	host, status, stored, current, install string
	err                                    error
}

func (m Move) read(ctx context.Context, host string) (row moveRow) {
	row.host = host
	row.err = m.within(ctx, host, func(ctx context.Context) error {
		srv, err := m.Links.store.Server(ctx)
		if err != nil {
			return err
		}
		row.status, row.stored = srv.Status, srv.ClusterID
		row.current = m.Links.licence.ClusterIdentifier(ctx)
		row.install, err = m.InstallID(ctx)
		return err
	})
	return row
}

func (m Move) within(ctx context.Context, host string, fn func(context.Context) error) (err error) {
	ctx, cancel := context.WithTimeout(ctx, moveContextLimit)
	defer cancel()
	ctx, leave, err := m.Enter(ctx, host)
	if err != nil {
		return err
	}
	defer leave()
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return fn(ctx)
}

func (m Move) hold(r moveRow, twins []string) string {
	switch {
	case r.stored == "":
		return "nothing to do: no cluster id is stored"
	case r.current == "":
		return "skipped: the current cluster id cannot be read"
	case r.current == r.stored:
		return "nothing to do: already on this cluster"
	case m.From != "" && r.stored != m.From:
		return "skipped: the stored cluster id is not the one in --from"
	case m.Only == "" && len(twins) > 0:
		return "skipped: same install id as " + strings.Join(twins, ", ") + ", so one of them is a copy. Name the right one with --context"
	}
	return ""
}

// Run lists the contexts and, with Apply, moves those that qualify. failed counts the contexts that could not be handled.
// Every context is read first, because a copy shows only by an install id that two of them share.
func (m Move) Run(ctx context.Context) (failed int, err error) {
	if m.Apply && m.From == "" {
		return 0, errors.New("--apply needs --from")
	}
	hosts := slices.Clone(m.Hosts)
	if m.Only != "" && !slices.Contains(hosts, m.Only) {
		hosts = append(hosts, m.Only)
	}
	slices.Sort(hosts)
	var rows []moveRow
	var unread []string
	installs := map[string][]string{}
	for _, h := range hosts {
		r := m.read(ctx, h)
		if r.err != nil {
			unread = append(unread, h)
		} else {
			installs[r.install] = append(installs[r.install], h)
		}
		if m.Only == "" || h == m.Only {
			rows = append(rows, r)
		}
	}
	stop := m.Apply && m.Only == "" && len(unread) > 0
	matched, moved := 0, 0
	var notes []string
	w := tabwriter.NewWriter(m.Out, 0, 4, 2, ' ', 0)
	line := func(r moveRow, result string) {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.host, orDash(r.status), orDash(r.stored), orDash(r.current), result)
	}
	_, _ = fmt.Fprintln(w, "CONTEXT\tSTATUS\tSTORED CLUSTER\tCURRENT CLUSTER\tRESULT")
	for _, r := range rows {
		if r.err != nil {
			failed++
			line(r, "failed: "+r.err.Error())
			continue
		}
		twins := slices.DeleteFunc(slices.Clone(installs[r.install]), func(h string) bool { return h == r.host })
		if m.Only != "" && len(twins) > 0 {
			notes = append(notes, "Warning: "+r.host+" has the same install id as "+strings.Join(twins, ", ")+", so one of them is a copy. Only go on if "+r.host+" is the live one.")
		}
		if why := m.hold(r, twins); why != "" {
			line(r, why)
			continue
		}
		matched++
		switch {
		case stop:
			line(r, "not moved: another context could not be read")
		case !m.Apply:
			line(r, "would be moved")
		default:
			if err := m.within(ctx, r.host, func(ctx context.Context) error { return m.Links.moved(ctx, m.From) }); err != nil {
				failed++
				line(r, "failed: "+err.Error())
				continue
			}
			moved++
			line(r, "moved")
		}
	}
	if err := w.Flush(); err != nil {
		return failed, err
	}
	if len(unread) > 0 {
		notes = append(notes, "Warning: could not read "+strings.Join(unread, ", ")+". A test restore there would not be noticed.")
	}
	switch {
	case stop:
		notes = append(notes, "Nothing was changed. --all --apply needs every context to be readable. Fix the ones above, or name one context with --context.")
	case m.Apply:
		notes = append(notes, fmt.Sprintf("%d of %d context(s) moved.", moved, len(rows)))
	default:
		notes = append(notes, fmt.Sprintf("Nothing was changed. %d of %d context(s) would be moved with --from <stored cluster> --apply.", matched, len(rows)))
	}
	_, err = fmt.Fprintf(m.Out, "\n%s\n", strings.Join(notes, "\n"))
	return failed, err
}

func orDash(v string) string {
	if v == "" {
		return "-"
	}
	return v
}
