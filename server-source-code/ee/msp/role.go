package msp

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

type LoginState struct {
	State, Message, SQL string
}

func loginState(ctx context.Context, d *database.DB) (LoginState, error) {
	return LoginState{State: "not_set_up", Message: "Client logins are set up when the first client user is added."}, nil
}

func ensureRole(ctx context.Context, d *database.DB) (LoginState, error) {
	return LoginState{State: "unsupported", Message: "Client logins are not available in this build."}, nil
}
