package main

import (
	"context"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

func TestWhichDatabaseTheLicenceIsReadFrom(t *testing.T) {
	main, other := &database.DB{}, &database.DB{}
	ctx := hostctx.WithDB(context.Background(), other)
	if got := licenceDatabase(main, nil, nil).DB(ctx); got != main {
		t.Error("plain: a client user's connection")
	}
	if got := licenceDatabase(main, hostctxtest.Registry(t), nil).DB(ctx); got != other {
		t.Error("Cloud: not the request's own database")
	}
	ws := hostctxtest.Workspaces(t, hostctxtest.NewSource(), nil)
	if got := licenceDatabase(main, nil, ws).DB(hostctx.WithMain(ctx, ws)); got != main {
		t.Error("main: a client user's connection")
	}
	if got := licenceDatabase(main, nil, ws).DB(hostctx.WithEntry(ctx, &hostctx.Entry{ID: "a", Host: "acme.example.test"})); got != other {
		t.Error("workspace: not its own database")
	}
}
