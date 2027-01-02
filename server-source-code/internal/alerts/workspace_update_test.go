package alerts

import (
	"context"
	"log/slog"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestOnlyWhoRunsTheServerHearsOfAServerUpdate(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	asked := 0
	defer func(f func(string) (string, error)) { lookupVersion = f }(lookupVersion)
	lookupVersion = func(string) (string, error) { asked++; return "99.0.0", nil }
	ws := hostctxtest.Workspaces(t, nil, nil)
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want bool
	}{
		{"workspace", hostctx.WithEntry(ctx, &hostctx.Entry{ID: "a", Host: "acme.example.test"}), false},
		{"main", hostctx.WithMain(ctx, ws), true},
	} {
		asked = 0
		log := slog.New(slog.DiscardHandler)
		if err := ProcessServerUpdate(tc.ctx, d, "2.2.0", "", nil, log); err != nil {
			t.Fatal(err)
		}
		if err := ProcessAgentUpdate(tc.ctx, d, t.TempDir(), "", nil, log); err != nil {
			t.Fatal(err)
		}
		var told bool
		if err := d.RawQueryRow(ctx, `SELECT update_available FROM settings`).Scan(&told); err != nil {
			t.Fatal(err)
		}
		if told != tc.want || (asked > 0) != tc.want {
			t.Errorf("%s: told %v, asked %d times", tc.name, told, asked)
		}
	}
}

func TestAServerVersionThatIsNotOneIsNotRecorded(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	defer func(f func(string) (string, error)) { lookupVersion = f }(lookupVersion)
	lookupVersion = func(string) (string, error) { return "9.9.9 call 0800 to update", nil }
	ctx := context.Background()
	if err := ProcessServerUpdate(ctx, d, "2.2.0", "", nil, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	var untouched bool
	if err := d.RawQueryRow(ctx, `SELECT latest_version IS NULL AND last_update_check IS NULL FROM settings`).Scan(&untouched); err != nil || !untouched {
		t.Fatal(untouched, err)
	}
}
