package migrate

import (
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var migrationName = regexp.MustCompile(`^(\d{6})_v\d+-\d+-\d+_[a-z0-9_]+\.(up|down)\.sql$`)

func TestMigrationSequence(t *testing.T) {
	for _, src := range []migrationSource{coreSource, eeSource} {
		t.Run(src.label, func(t *testing.T) {
			checkSequence(t, src)
		})
	}
}

func checkSequence(t *testing.T, src migrationSource) {
	entries, err := fs.ReadDir(src.fsys, src.dir)
	if err != nil {
		t.Fatal(err)
	}

	dirs := map[int]map[string]string{}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			t.Errorf("unexpected migration file name %q", e.Name())
			continue
		}
		v, _ := strconv.Atoi(m[1])
		if dirs[v] == nil {
			dirs[v] = map[string]string{}
		}
		if prev, ok := dirs[v][m[2]]; ok {
			t.Errorf("version %d has two %s migrations: %s and %s", v, m[2], prev, e.Name())
		}
		dirs[v][m[2]] = e.Name()
	}

	if len(dirs) == 0 {
		t.Fatal("no migrations embedded")
	}
	highest := 0
	for v := range dirs {
		highest = max(highest, v)
	}
	for v := 1; v <= highest; v++ {
		files, ok := dirs[v]
		if !ok {
			t.Errorf("migration version %06d is missing; versions must be contiguous", v)
			continue
		}
		for _, d := range []string{"up", "down"} {
			if _, ok := files[d]; !ok {
				t.Errorf("migration version %06d has no %s file", v, d)
			}
		}
	}
}

var (
	eeAddColumn   = regexp.MustCompile(`(?i)ALTER TABLE\s+(\w+)\s+ADD COLUMN IF NOT EXISTS\s+(\w+)`)
	eeCreateIndex = regexp.MustCompile(`(?i)CREATE (?:UNIQUE )?INDEX IF NOT EXISTS\s+(\w+)`)
	eeCreateTable = regexp.MustCompile(`(?i)CREATE TABLE IF NOT EXISTS\s+(\w+)`)
	eeAlertType   = regexp.MustCompile(`(?i)alert_type\s*=\s*'(\w+)'`)
	sqlComment    = regexp.MustCompile(`--[^\n]*`)
)

func TestCoreMigrationsDoNotReferenceEESchema(t *testing.T) {
	type column struct{ table, name string }
	var columns []column
	var names []string

	eeFiles, err := fs.Glob(eeSource.fsys, "*.sql")
	if err != nil || len(eeFiles) == 0 {
		t.Fatalf("no EE migrations found: %v", err)
	}
	for _, f := range eeFiles {
		b, err := fs.ReadFile(eeSource.fsys, f)
		if err != nil {
			t.Fatal(err)
		}
		body := string(b)
		for _, m := range eeAddColumn.FindAllStringSubmatch(body, -1) {
			columns = append(columns, column{strings.ToLower(m[1]), strings.ToLower(m[2])})
		}
		for _, re := range []*regexp.Regexp{eeCreateIndex, eeCreateTable, eeAlertType} {
			for _, m := range re.FindAllStringSubmatch(body, -1) {
				names = append(names, strings.ToLower(m[1]))
			}
		}
	}

	if len(columns) == 0 || len(names) == 0 {
		t.Fatalf("parsed no EE columns (%d) or objects (%d)", len(columns), len(names))
	}

	coreFiles, err := fs.Glob(coreSource.fsys, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range coreFiles {
		b, err := fs.ReadFile(coreSource.fsys, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range strings.Split(strings.ToLower(sqlComment.ReplaceAllString(string(b), "")), ";") {
			for _, n := range names {
				if containsWord(stmt, n) {
					t.Errorf("%s references EE object %q", f, n)
				}
			}
			for _, c := range columns {
				if containsWord(stmt, c.table) && containsWord(stmt, c.name) {
					t.Errorf("%s references EE column %s.%s", f, c.table, c.name)
				}
			}
		}
	}
}

func containsWord(s, word string) bool {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(word) + `\b`).MatchString(s)
}

func TestWithMigrationsTable(t *testing.T) {
	got, err := withMigrationsTable("postgres://u:p%40ss@h:5432/db?sslmode=require&connect_timeout=5", eeMigrationsTable)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"sslmode=require", "connect_timeout=5", "x-migrations-table=ee_schema_migrations", "u:p%40ss@h:5432/db"} {
		if !strings.Contains(got, want) {
			t.Errorf("withMigrationsTable lost %q: %s", want, got)
		}
	}
	if !strings.Contains(dirtyRecoveryMessage(got, 3, againStart), "UPDATE ee_schema_migrations SET version = 2") {
		t.Errorf("dirty recovery for EE must target ee_schema_migrations")
	}
	if _, err := withMigrationsTable("postgres://u:s3cr%zzet@h/db", eeMigrationsTable); err == nil || strings.Contains(err.Error(), "s3cr") {
		t.Errorf("want a non-leaking error for a malformed URL, got %v", err)
	}
}
