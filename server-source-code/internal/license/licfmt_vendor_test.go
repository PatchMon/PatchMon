package license

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

type vectorFile struct {
	Cases []struct {
		Name    string `json:"name"`
		Token   string `json:"token"`
		Keyring []struct {
			Kid       string       `json:"kid"`
			Class     licfmt.Class `json:"class"`
			PublicKey string       `json:"public_key"`
		} `json:"keyring"`
		InstallID    string   `json:"install_id"`
		Now          string   `json:"now"`
		KnownModules []string `json:"known_modules"`
		KnownLimits  []string `json:"known_limits"`
		Expect       struct {
			Result      string         `json:"result"`
			Error       licfmt.Code    `json:"error"`
			InGrace     bool           `json:"in_grace"`
			Trial       bool           `json:"trial"`
			Modules     []string       `json:"modules"`
			Limits      map[string]int `json:"limits"`
			OverLimit   string         `json:"over_limit"`
			Label       string         `json:"label"`
			LabelColour string         `json:"label_colour"`
		} `json:"expect"`
	} `json:"cases"`
}

func TestVendoredVectors(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("licfmt", "testdata", "vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vf vectorFile
	if err := json.Unmarshal(raw, &vf); err != nil {
		t.Fatal(err)
	}
	if len(vf.Cases) < 98 {
		t.Fatalf("expected at least 98 vectors, got %d", len(vf.Cases))
	}
	for _, c := range vf.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var keys []licfmt.Key
			for _, k := range c.Keyring {
				pk, err := base64.StdEncoding.DecodeString(k.PublicKey)
				if err != nil {
					t.Fatal(err)
				}
				keys = append(keys, licfmt.Key{Kid: k.Kid, Class: k.Class, PublicKey: pk})
			}
			kr, err := licfmt.NewKeyring(keys...)
			if err != nil {
				t.Fatal(err)
			}
			now, err := time.Parse(licfmt.TimeLayout, c.Now)
			if err != nil {
				t.Fatal(err)
			}
			res, err := licfmt.Verify(c.Token, kr, licfmt.Options{InstallID: c.InstallID, Now: now, KnownModules: c.KnownModules, KnownLimits: c.KnownLimits})
			if c.Expect.Result == "reject" {
				if got := licfmt.CodeOf(err); got != c.Expect.Error {
					t.Fatalf("want %s, got %v", c.Expect.Error, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("want accept, got %v", err)
			}
			if res.InGrace != c.Expect.InGrace || res.Payload.Trial != c.Expect.Trial {
				t.Fatalf("in_grace=%v trial=%v", res.InGrace, res.Payload.Trial)
			}
			if strings.Join(res.Modules, ",") != strings.Join(c.Expect.Modules, ",") {
				t.Fatalf("modules %v, want %v", res.Modules, c.Expect.Modules)
			}
			if !maps.Equal(res.Limits, c.Expect.Limits) || res.Payload.OverLimit != c.Expect.OverLimit {
				t.Fatalf("limits %v %q, want %v %q", res.Limits, res.Payload.OverLimit, c.Expect.Limits, c.Expect.OverLimit)
			}
			if res.Payload.Label != c.Expect.Label || res.Payload.LabelColour != c.Expect.LabelColour {
				t.Fatalf("label %q %q, want %q %q", res.Payload.Label, res.Payload.LabelColour, c.Expect.Label, c.Expect.LabelColour)
			}
		})
	}
}

func TestVendoredLicfmtMatchesProvenance(t *testing.T) {
	f, err := os.Open(filepath.Join("licfmt", "PROVENANCE"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	listed := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 3 || fields[0] != "sha256" {
			continue
		}
		b, err := os.ReadFile(filepath.Join("licfmt", fields[2]))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != fields[1] {
			t.Errorf("%s differs from the vendored copy; re-vendor instead of editing", fields[2])
		}
		listed[fields[2]] = true
	}
	err = filepath.WalkDir("licfmt", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == "PROVENANCE" {
			return err
		}
		rel, _ := filepath.Rel("licfmt", path)
		if !listed[filepath.ToSlash(rel)] {
			t.Errorf("%s is not listed in PROVENANCE", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func walkGo(t *testing.T, fn func(path, src string)) {
	t.Helper()
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "node_modules" || d.Name() == "static" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fn(filepath.ToSlash(path), string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNoSigningOutsideTests(t *testing.T) {
	walkGo(t, func(path, src string) {
		if strings.Contains(path, "internal/license/licfmt/") {
			return
		}
		for _, bad := range []string{"licfmt.Sign(", "ed25519.Sign(", "ed25519.NewKeyFromSeed(", "test-vector-"} {
			if strings.Contains(src, bad) {
				t.Errorf("%s contains %q outside test code", path, bad)
			}
		}
	})
}

func TestCoreDoesNotImportEE(t *testing.T) {
	walkGo(t, func(path, src string) {
		if !strings.Contains(path, "/internal/") {
			return
		}
		for _, line := range strings.Split(src, "\n") {
			l := strings.TrimSpace(line)
			if strings.Contains(l, `"github.com/PatchMon/PatchMon/server-source-code/ee`) &&
				!strings.Contains(l, `server-source-code/ee/migrations"`) {
				t.Errorf("%s imports ee: %s", path, l)
			}
		}
	})
}

func TestDefaultKeyringHasNoDevKey(t *testing.T) {
	kr, err := CompiledKeyring()
	if err != nil {
		t.Fatal(err)
	}
	for kid, k := range kr {
		if k.Class == licfmt.ClassDev {
			t.Errorf("default build trusts dev key %s", kid)
		}
	}
}
