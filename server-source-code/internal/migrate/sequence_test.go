package migrate

import (
	"regexp"
	"strconv"
	"testing"
)

var migrationName = regexp.MustCompile(`^(\d{6})_v\d+-\d+-\d+_[a-z0-9_]+\.(up|down)\.sql$`)

func TestMigrationSequence(t *testing.T) {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}

	dirs := map[int]map[string]string{}
	for _, e := range entries {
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
