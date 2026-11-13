package config

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func TestRebootsEnabledCanOnlyBlock(t *testing.T) {
	f, tr := false, true
	cases := []struct {
		env  string
		db   *bool
		want bool
	}{
		{"", nil, true},
		{"", &f, false},
		{"true", &f, false},
		{"false", &tr, false},
		{"0", nil, false},
		{"No", nil, false},
		{" OFF ", nil, false},
		{"yes", nil, true},
		{"true", &tr, true},
	}
	for _, c := range cases {
		t.Setenv("REBOOTS_ENABLED", c.env)
		if got := ResolveConfig(context.Background(), &Config{}, &models.Settings{RebootsEnabled: c.db}).RebootsEnabled; got != c.want {
			t.Errorf("env %q db %v: %v, want %v", c.env, c.db, got, c.want)
		}
	}
	t.Setenv("REBOOTS_ENABLED", "false")
	if ResolveConfig(context.Background(), &Config{}, nil).RebootsEnabled {
		t.Error("with no settings row the environment still blocks")
	}
}
