// Command gen downloads the pinned Microsoft baselines and writes the embedded rule files
// plus SHA256SUMS. With -check it regenerates in memory and fails on any difference.
//
//	go run ./internal/integrations/compliance/winbaseline/gen [-check] [-cache dir]
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"patchmon-agent/internal/integrations/compliance/winbaseline"
	"patchmon-agent/internal/integrations/compliance/winbaseline/convert"
)

const (
	docs2025  = "e6a3fd8d63a93d184c22fbceedb6e2c349f29c33"
	docsOlder = "c0102f05128130f985149295393b809084c0b50d"
	osconfig  = "d0fbae55899278d352acc25dcd1ef05be6074127"
	docsPath  = "https://raw.githubusercontent.com/MicrosoftDocs/azure-docs/%s/articles/governance/policy/samples/%s"
	manifests = "https://raw.githubusercontent.com/microsoft/osconfig/%s/manifests/%s"
	maxSource = 4 << 20
)

type source struct{ url, sha256 string }

func main() {
	out := flag.String("out", "internal/integrations/compliance/winbaseline/data", "data directory")
	cache := flag.String("cache", "", "directory for the downloaded sources")
	check := flag.Bool("check", false, "regenerate and fail if the data directory differs")
	pin := flag.Bool("pin", false, "print the checksums of the sources")
	flag.Parse()

	src := map[string][]byte{}
	for name, s := range sources {
		data, err := fetch(name, s.url, *cache)
		if err != nil {
			log.Fatalf("%s: %v", name, err)
		}
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if *pin {
			fmt.Printf("%s %s\n", got, name)
			continue
		} else if got != s.sha256 {
			log.Fatalf("%s: sha256 is %s, want %s", name, got, s.sha256)
		}
		src[name] = data
	}

	if *pin {
		return
	}

	files := map[string][]byte{}
	var all [][]byte
	var older []*winbaseline.Bundle
	for _, year := range []int{2016, 2019, 2022} {
		byRole := map[string][]byte{}
		for role, suffix := range roleFiles {
			byRole[role] = src[fmt.Sprintf("%d-%s.yaml", year, suffix)]
			all = append(all, byRole[role])
		}
		b, err := convert.Older(year, string(src["older.md"]), "azure-docs "+docsOlder[:8]+", osconfig "+osconfig[:8], byRole)
		if err != nil {
			log.Fatalf("Windows Server %d: %v", year, err)
		}
		older = append(older, b)
	}
	names, err := convert.Names(all...)
	if err != nil {
		log.Fatal(err)
	}
	b, err := convert.Server2025(string(src["2025.md"]), "azure-docs "+docs2025[:8], names, older...)
	if err != nil {
		log.Fatalf("Windows Server 2025: %v", err)
	}
	convert.SameSeverity(b, older...)
	for _, o := range append(older, b) {
		add(files, o)
	}

	var sums bytes.Buffer
	for _, year := range []int{2016, 2019, 2022, 2025} {
		name := fmt.Sprintf("windows-%d.json", year)
		sum := sha256.Sum256(files[name])
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	files["SHA256SUMS"] = sums.Bytes()

	for name, data := range files {
		path := filepath.Join(*out, name)
		if *check {
			have, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(have, data) {
				log.Fatalf("%s is not what the generator produces", name)
			}
			continue
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			log.Fatal(err)
		}
	}
}

func add(files map[string][]byte, b *winbaseline.Bundle) {
	var buf bytes.Buffer
	if err := winbaseline.EncodeBundle(&buf, b); err != nil {
		log.Fatal(err)
	}
	files[fmt.Sprintf("windows-%d.json", b.OS)] = buf.Bytes()
	fmt.Printf("Windows Server %d: %d rules, dc %d, member %d, workgroup %d, %d bytes\n", b.OS, len(b.Rules),
		len(b.ForRole(winbaseline.RoleDomainController)), len(b.ForRole(winbaseline.RoleMember)), len(b.ForRole(winbaseline.RoleWorkgroup)), buf.Len())
}

func fetch(name, url, cache string) ([]byte, error) {
	if cache != "" {
		if data, err := os.ReadFile(filepath.Join(cache, name)); err == nil {
			return data, nil
		}
	}
	client := &http.Client{Timeout: time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSource))
	if err != nil {
		return nil, err
	}
	if cache != "" {
		return data, os.WriteFile(filepath.Join(cache, name), data, 0o644)
	}
	return data, nil
}
