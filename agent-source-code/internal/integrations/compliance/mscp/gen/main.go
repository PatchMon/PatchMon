// Command gen downloads pinned mSCP releases and writes the embedded bundles
// plus SHA256SUMS. With -check it regenerates in memory and fails on any diff.
//
//	go run ./internal/integrations/compliance/mscp/gen [-check] [-cache dir]
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing/fstest"
	"time"

	"patchmon-agent/internal/integrations/compliance/mscp"
	"patchmon-agent/internal/integrations/compliance/mscp/convert"
)

type release struct {
	major  int
	tag    string
	sha256 string
}

var releases = []release{
	{13, "ventura_rev6", "4515ed49829c1324288ff7d5ed057b5256060190e3de8cafc71f2f94f2a9daf8"},
	{14, "sonoma_rev5", "714267fe43ca9523d7047421cda9f622f9c5e38a6ff66fd55c8ff5ed114e76b7"},
	{15, "sequoia_rev4", "280c23fb548114f5be90f041fd89de29f8608ebe35eb2393af269353fa76e5b6"},
	{26, "tahoe_rev3", "2dcd1ff9c0f4353432b1b3a2b0cf7fb49a1574c9cf3e7240d3ed1f2f22bd9a61"},
	{27, "release_27.0", "8de05795a4a515ce2c92b66551f3761ba4ab597cac17db2ee0c8e3e19ba386bc"},
}

const maxTarball = 64 << 20

func main() {
	out := flag.String("out", "internal/integrations/compliance/mscp/data", "data directory")
	cache := flag.String("cache", "", "directory holding <tag>.tar.gz to use instead of downloading")
	check := flag.Bool("check", false, "regenerate and fail if the data directory differs")
	flag.Parse()

	files := map[string][]byte{}
	var sums bytes.Buffer
	for _, rel := range releases {
		raw, err := fetch(rel, *cache)
		if err != nil {
			log.Fatalf("%s: %v", rel.tag, err)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != rel.sha256 {
			log.Fatalf("%s: sha256 mismatch: got %s want %s", rel.tag, got, rel.sha256)
		}
		fsys, err := untar(raw)
		if err != nil {
			log.Fatalf("%s: %v", rel.tag, err)
		}
		b, err := convert.Convert(fsys, convert.Options{Source: rel.tag, OSMajor: rel.major})
		if err != nil {
			log.Fatalf("%s: %v", rel.tag, err)
		}
		var buf bytes.Buffer
		if err := mscp.EncodeBundle(&buf, b); err != nil {
			log.Fatal(err)
		}
		name := fmt.Sprintf("macos-%d.json", rel.major)
		files[name] = buf.Bytes()
		fileSum := sha256.Sum256(buf.Bytes())
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(fileSum[:]), name)
		fmt.Printf("macOS %d  %-14s %7d bytes  %d rules\n", rel.major, rel.tag, buf.Len(), len(b.Rules))
		for _, bl := range b.Baselines {
			fmt.Printf("    %-18s %d\n", bl.ID, len(bl.Rules))
		}
	}
	files["SHA256SUMS"] = sums.Bytes()

	if *check {
		diff := false
		for name, want := range files {
			got, err := os.ReadFile(filepath.Join(*out, name))
			if err != nil || !bytes.Equal(got, want) {
				fmt.Printf("DIFF %s\n", name)
				diff = true
			}
		}
		if diff {
			log.Fatal("embedded mSCP data does not match the pinned releases; rerun gen without -check")
		}
		fmt.Println("embedded mSCP data matches the pinned releases")
		return
	}

	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(*out, name), data, 0o644); err != nil {
			log.Fatal(err)
		}
	}
}

func fetch(rel release, cache string) ([]byte, error) {
	if cache != "" {
		data, err := os.ReadFile(filepath.Join(cache, rel.tag+".tar.gz"))
		if err == nil {
			return data, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	url := "https://github.com/usnistgov/macos_security/archive/refs/tags/" + rel.tag + ".tar.gz"
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxTarball))
}

func untar(raw []byte) (fstest.MapFS, error) {
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	fsys := fstest.MapFS{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fsys, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		parts := strings.SplitN(h.Name, "/", 2)
		if len(parts) != 2 || !strings.HasSuffix(parts[1], ".yaml") && !strings.HasSuffix(parts[1], ".yml") {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, 4<<20))
		if err != nil {
			return nil, err
		}
		fsys[parts[1]] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
}
