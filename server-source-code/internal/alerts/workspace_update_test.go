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
	ws := hostctxtest.Workspaces(t, hostctxtest.NewSource(), nil)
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
