// Package main runs database migrations using golang-migrate with embedded SQL files.
// Usage:
//
//	migrate up        - run all pending core migrations, then all pending EE migrations
//	migrate down      - roll back the last core migration (never touches EE)
//	migrate force V   - set the core migration version (e.g. for baselining)
//	migrate version   - print the core and EE versions
//	migrate ee <up|down|force V|version> - the same, against the EE sequence (ee_schema_migrations)
//
// Requires DATABASE_URL environment variable.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	ourmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
)

const usage = "Usage: migrate [up|down|force VERSION|version] | migrate ee [up|down|force VERSION|version]"

type sequence struct {
	label string
	open  func(string) (*migrate.Migrate, error)
}

var (
	core = sequence{"core", ourmigrate.Open}
	ee   = sequence{"ee", ourmigrate.OpenEE}
)

func main() {
	flag.Parse()
	args := flag.Args()

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		fmt.Fprintln(os.Stderr, "DATABASE_URL environment variable is required")
		os.Exit(1)
	}
	if len(args) == 0 {
		fail(usage)
	}

	seqs := []sequence{core}
	switch args[0] {
	case "ee":
		seqs, args = []sequence{ee}, args[1:]
		if len(args) == 0 {
			fail(usage)
		}
	case "up", "version":
		seqs = []sequence{core, ee}
	}

	if args[0] == "up" || args[0] == "down" {
		if _, err := ourmigrate.DropLeftoverClientViews(dbURL); err != nil {
			fmt.Fprintln(os.Stderr, "could not remove client views left by a database crash:", err)
		}
	}
	for _, s := range seqs {
		if err := run(s, dbURL, args); err != nil {
			fail(err.Error())
		}
	}
}

func briefErr(err error) error {
	brief, _ := ourmigrate.WithoutStatement(err)
	return brief
}

func run(s sequence, dbURL string, args []string) error {
	m, err := s.open(dbURL)
	if err != nil {
		return fmt.Errorf("failed to create %s migrate instance: %w", s.label, err)
	}
	defer func() { _, _ = m.Close() }()

	switch args[0] {
	case "up":
		upErr := m.Up()
		if errors.Is(upErr, migrate.ErrNoChange) {
			fmt.Printf("%s: no migrations to run (already up to date)\n", s.label)
			return nil
		}
		if upErr != nil {
			return fmt.Errorf("%s migration up failed: %w", s.label, briefErr(upErr))
		}
		fmt.Printf("%s: migrations completed successfully\n", s.label)
	case "down":
		if _, _, err := m.Version(); errors.Is(err, migrate.ErrNilVersion) {
			fmt.Printf("%s: no migrations to roll back\n", s.label)
			return nil
		}
		downErr := m.Steps(-1)
		if errors.Is(downErr, migrate.ErrNoChange) {
			fmt.Printf("%s: no migrations to roll back\n", s.label)
			return nil
		}
		if downErr != nil {
			return fmt.Errorf("%s migration down failed: %w", s.label, briefErr(downErr))
		}
		fmt.Printf("%s: rollback completed successfully\n", s.label)
	case "force":
		if len(args) < 2 {
			return errors.New("usage: migrate [ee] force VERSION")
		}
		var version int
		if _, err := fmt.Sscanf(args[1], "%d", &version); err != nil {
			return fmt.Errorf("invalid version: %s", args[1])
		}
		if err := m.Force(version); err != nil {
			return fmt.Errorf("%s force failed: %w", s.label, err)
		}
		fmt.Printf("%s: forced version to %d\n", s.label, version)
	case "version":
		version, dirty, err := m.Version()
		if errors.Is(err, migrate.ErrNilVersion) {
			fmt.Printf("%s: no migrations applied yet\n", s.label)
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s version check failed: %w", s.label, err)
		}
		fmt.Printf("%s: version %d (dirty: %v)\n", s.label, version, dirty)
	default:
		return fmt.Errorf("unknown command: %s\n%s", args[0], usage)
	}
	return nil
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}
