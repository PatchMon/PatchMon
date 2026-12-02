package database

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestNormalizeURL(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"plain", "postgresql://u:pw@db:5432/x", "postgresql://u:pw@db:5432/x"},
		{"at in password", "postgresql://u:p@ss@db:5432/x", "postgresql://u:p%40ss@db:5432/x"},
		{"several ats", "postgres://u:a@b@c@db/x?sslmode=disable", "postgres://u:a%40b%40c@db/x?sslmode=disable"},
		{"at in user", "postgresql://u@corp:pw@db/x", "postgresql://u%40corp:pw@db/x"},
		{"already escaped", "postgresql://u:p%40ss@db:5432/x", "postgresql://u:p%40ss@db:5432/x"},
		{"no path", "postgresql://u:p@ss@db", "postgresql://u:p%40ss@db"},
		{"at in query only", "postgresql://u:pw@db/x?application_name=a@b", "postgresql://u:pw@db/x?application_name=a@b"},
		{"no userinfo", "postgresql://db:5432/x", "postgresql://db:5432/x"},
		{"keyword form", "host=db password=p@ss", "host=db password=p@ss"},
		{"other scheme", "redis://u:p@ss@db", "redis://u:p@ss@db"},
		{"empty", "", ""},
		{"query at without path", "postgresql://db?application_name=a@b", "postgresql://db/?application_name=a@b"},
		{"query at with port", "postgresql://u:p@ss@db:5432?application_name=x@y", "postgresql://u:p%40ss@db:5432/?application_name=x@y"},
		{"query without at", "postgresql://db:5432?sslmode=disable", "postgresql://db:5432?sslmode=disable"},
		{"ipv6", "postgresql://u:p@ss@[::1]:5432/x", "postgresql://u:p%40ss@[::1]:5432/x"},
		{"multi host", "postgresql://u:p@ss@h1:5432,h2:5433/x", "postgresql://u:p%40ss@h1:5432,h2:5433/x"},
		{"colon in password", "postgresql://u:p@ss:w@rd@db/x", "postgresql://u:p%40ss:w%40rd@db/x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeURL(tc.in); got != tc.want {
				t.Fatalf("NormalizeURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestNormalizeURLParsesLikeBefore(t *testing.T) {
	cfg, err := pgx.ParseConfig(NormalizeURL("postgresql://patchmon_user:p@ss:w@rd@database:5432/patchmon_db"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "database" || cfg.User != "patchmon_user" || cfg.Password != "p@ss:w@rd" || cfg.Database != "patchmon_db" {
		t.Fatalf("got host=%q user=%q password=%q db=%q", cfg.Host, cfg.User, cfg.Password, cfg.Database)
	}
}
