package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patchmon-agent/internal/release"
)

func TestLoadSeedPrefersKeyFile(t *testing.T) {
	want := bytes.Repeat([]byte{7}, 32)
	p := filepath.Join(t.TempDir(), "seed")
	if err := os.WriteFile(p, []byte(base64.StdEncoding.EncodeToString(want)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyEnv, base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)))
	got, err := loadSeed(p)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %x, %v", got, err)
	}
	if _, err := loadSeed(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a missing key file was accepted")
	}
	if err := os.WriteFile(p, []byte("not base64!"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSeed(p); err == nil || !strings.Contains(err.Error(), p) {
		t.Fatalf("bad key file: %v", err)
	}
}

type zipEntry struct {
	name, body string
	link       bool
}

func makeZip(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Store}
		mode := os.FileMode(0o644)
		if e.link {
			mode = os.ModeSymlink | 0o777
		}
		h.SetMode(mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractDatastreamsRefusesLinks(t *testing.T) {
	data := makeZip(t, []zipEntry{
		{name: "d/ssg-ok-ds.xml", body: "<?xml ok"},
		{name: "d/ssg-evil-ds.xml", body: "/home/me/.patchmon-release-signing/agent-release.seed", link: true},
	})
	dest := filepath.Join(t.TempDir(), "out")
	if err := extractDatastreams(data, dest); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("extracted before refusing")
	}
}

func TestExtractDatastreamsKeepsOnlyXMLDatastreams(t *testing.T) {
	data := makeZip(t, []zipEntry{
		{name: "a/", body: ""},
		{name: "a/ssg-rhel9-ds.xml", body: "<?xml rhel"},
		{name: "a/README", body: "x"},
		{name: "a/ssg-rhel9-xccdf.xml", body: "<?xml x"},
	})
	dest := filepath.Join(t.TempDir(), "out")
	if err := extractDatastreams(data, dest); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dest)
	if len(entries) != 1 || entries[0].Name() != "ssg-rhel9-ds.xml" {
		t.Fatalf("entries = %v", entries)
	}
	bad := makeZip(t, []zipEntry{{name: "ssg-x-ds.xml", body: "not xml"}})
	if err := extractDatastreams(bad, filepath.Join(t.TempDir(), "o")); err == nil {
		t.Fatal("non-XML datastream accepted")
	}
	dup := makeZip(t, []zipEntry{{name: "a/ssg-x-ds.xml", body: "<?xml 1"}, {name: "b/ssg-x-ds.xml", body: "<?xml 2"}})
	if err := extractDatastreams(dup, filepath.Join(t.TempDir(), "o")); err == nil {
		t.Fatal("duplicate datastream name accepted")
	}
}

func TestSSGFetchChecksBothSums(t *testing.T) {
	data := makeZip(t, []zipEntry{{name: "x/ssg-debian12-ds.xml", body: "<?xml d"}})
	sum := sha512.Sum512(data)
	good := hex.EncodeToString(sum[:])
	published := good
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.2.3/scap-security-guide-1.2.3.zip":
			_, _ = w.Write(data)
		case "/v1.2.3/scap-security-guide-1.2.3.zip.sha512":
			_, _ = w.Write([]byte(published + "  scap-security-guide-1.2.3.zip\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	run := func(pin string) (string, error) {
		dest := filepath.Join(t.TempDir(), "ssg")
		return dest, ssgFetch([]string{"--version", "1.2.3", "--sha512", pin, "--dest", dest, "--base-url", srv.URL})
	}
	dest, err := run(good)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := os.ReadFile(filepath.Join(dest, ".ssg-version")); string(v) != "1.2.3\n" {
		t.Fatalf(".ssg-version = %q", v)
	}
	if _, err := run(strings.Repeat("a", 128)); err == nil || !strings.Contains(err.Error(), "pinned") {
		t.Fatalf("wrong pin: %v", err)
	}
	published = strings.Repeat("b", 128)
	if _, err := run(good); err == nil || !strings.Contains(err.Error(), "published") {
		t.Fatalf("wrong published sum: %v", err)
	}
}

func TestBundleSerialFollowsPrevious(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "root.seed")
	if err := keygen([]string{root}); err != nil {
		t.Fatal(err)
	}
	seed, err := loadSeed(root)
	if err != nil {
		t.Fatal(err)
	}
	rootPub := release.EncodePublicKey(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
	_, k1 := mustPair(t)
	_, k2 := mustPair(t)
	first := filepath.Join(dir, "1.bundle")
	if err := makeBundle([]string{"--key-file", root, "--chain", "release", "--serial", "1", "--endorse", "release:" + k1 + ":2.3.0", "--out", first}); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(dir, "2.bundle")
	if err := makeBundle([]string{"--key-file", root, "--previous", first, "--revoke", k2, "--out", second}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(second)
	b, err := release.ParseBundle(data)
	if err != nil || b.Serial != 2 || len(b.Statements) != 2 {
		t.Fatalf("serial %d statements %+v: %v", b.Serial, b.Statements, err)
	}
	if b.Statements[0].Op != release.OpEndorse || b.Statements[0].Key != k1 || b.Statements[0].MinVersion != "2.3.0" || b.Statements[1].Op != release.OpRevoke || b.Statements[1].Key != k2 {
		t.Fatalf("bundle 2 did not carry bundle 1 forward: %+v", b.Statements)
	}
	if err := verifyBundle([]string{"--root", rootPub, "--covers", first, "--release", second}); err != nil {
		t.Fatal(err)
	}
	if err := verifyBundle([]string{"--root", rootPub, "--covers", second, first}); err == nil {
		t.Fatal("bundle 1 covered bundle 2")
	}
	other := filepath.Join(dir, "other.seed")
	if err := keygen([]string{other}); err != nil {
		t.Fatal(err)
	}
	forged := filepath.Join(dir, "forged.bundle")
	if err := makeBundle([]string{"--key-file", other, "--chain", "release", "--serial", "1", "--out", forged}); err != nil {
		t.Fatal(err)
	}
	if err := verifyBundle([]string{"--root", rootPub, "--covers", forged, second}); err == nil {
		t.Fatal("--covers trusted an earlier bundle from another root")
	}
	if err := makeBundle([]string{"--key-file", root, "--previous", second, "--endorse", "release:" + k2, "--out", filepath.Join(dir, "3.bundle")}); err == nil {
		t.Fatal("a revoked key was endorsed again")
	}
	edge := filepath.Join(dir, "edge.bundle")
	if err := makeBundle([]string{"--key-file", root, "--chain", "edge", "--serial", "1", "--endorse", "edge:" + mustKeyString(t), "--out", edge}); err != nil {
		t.Fatal(err)
	}
	if err := verifyBundle([]string{"--root", rootPub, "--release", edge}); err == nil {
		t.Fatal("a bundle endorsing an edge key passed --release")
	}
	if err := verifyBundle([]string{"--root", rootPub, "--covers", second, edge}); err == nil {
		t.Fatal("an edge-chain bundle covered a release-chain bundle")
	}
	if err := makeBundle([]string{"--key-file", root, "--previous", second, "--chain", "edge", "--out", filepath.Join(dir, "mixed")}); err == nil {
		t.Fatal("--chain edge continued a release chain")
	}
	if err := makeBundle([]string{"--key-file", root, "--serial", "1", "--out", filepath.Join(dir, "nochain")}); err == nil {
		t.Fatal("a first bundle without --chain was written")
	}
	if err := makeBundle([]string{"--key-file", root, "--chain", "release", "--serial", "1001", "--out", filepath.Join(dir, "far")}); err == nil {
		t.Fatal("a first bundle above the serial step was written")
	}
	if err := makeBundle([]string{"--key-file", root, "--previous", second, "--serial", "9", "--out", filepath.Join(dir, "jump")}); err == nil {
		t.Fatal("--serial was accepted with --previous from the same root")
	}
	newRoot := filepath.Join(dir, "new-root.seed")
	if err := keygen([]string{newRoot}); err != nil {
		t.Fatal(err)
	}
	newSeed, err := loadSeed(newRoot)
	if err != nil {
		t.Fatal(err)
	}
	newPub := release.EncodePublicKey(ed25519.NewKeyFromSeed(newSeed).Public().(ed25519.PublicKey))
	rotated := filepath.Join(dir, "rotated.bundle")
	if err := makeBundle([]string{"--key-file", newRoot, "--previous", second, "--out", rotated}); err == nil {
		t.Fatal("a new root continued another root's bundle without --new-root")
	}
	if err := makeBundle([]string{"--key-file", newRoot, "--previous", forged, "--new-root", "--root", rootPub, "--out", rotated}); err == nil {
		t.Fatal("--new-root continued a bundle no trusted root signed")
	}
	if err := makeBundle([]string{"--key-file", root, "--previous", second, "--root", rootPub, "--out", filepath.Join(dir, "rootonly")}); err == nil || !strings.Contains(err.Error(), "--root is only") {
		t.Fatalf("--root without --new-root: %v", err)
	}
	if err := makeBundle([]string{"--key-file", root, "--previous", second, "--new-root", "--out", filepath.Join(dir, "same")}); err == nil {
		t.Fatal("--new-root was accepted for the same root")
	}
	if err := makeBundle([]string{"--key-file", newRoot, "--previous", second, "--new-root", "--root", rootPub, "--out", rotated}); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(rotated)
	if rb, err := release.ParseBundle(data); err != nil || rb.Serial != 1 || len(rb.Statements) != 2 {
		t.Fatalf("first bundle from a new root: %+v %v", rb, err)
	}
	if err := verifyBundle([]string{"--root", rootPub, "--root", newPub, "--release", "--covers", second, rotated}); err != nil {
		t.Fatalf("a new root's first bundle covering the old root's last: %v", err)
	}
	if err := verifyBundle([]string{"--root", rootPub, second}); err != nil {
		t.Fatal(err)
	}
	if err := verifyBundle([]string{"--root", k1, second}); err == nil {
		t.Fatal("verified against the wrong root")
	}
	if err := makeBundle([]string{"--key-file", root, "--chain", "release", "--serial", "3", "--endorse", "nightly:" + k1, "--out", filepath.Join(dir, "x")}); err == nil {
		t.Fatal("unknown track accepted")
	}
}

func mustPair(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return priv, release.EncodePublicKey(pub)
}

func mustKeyString(t *testing.T) string {
	t.Helper()
	_, k := mustPair(t)
	return k
}

func TestWriteNewAtomicRefusesAnExistingFileAndLeavesNoTemporary(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "keys.bundle.new")
	if err := writeNewAtomic(p, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeNewAtomic(p, []byte("two\n"), 0o644); err == nil {
		t.Fatal("an existing file was replaced")
	}
	if data, err := os.ReadFile(p); err != nil || string(data) != "one\n" {
		t.Fatalf("%q %v", data, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("left behind %v %v", entries, err)
	}
}

func TestWriteNewAtomicNeverFallsBackToRename(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "keys.bundle.new")
	failed := errors.New("links not supported")
	prev := linkFile
	t.Cleanup(func() { linkFile = prev })
	linkFile = func(string, string) error { return failed }
	if err := writeNewAtomic(p, []byte("one\n"), 0o644); !errors.Is(err, failed) {
		t.Fatalf("err = %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("left behind %v %v", entries, err)
	}
}
