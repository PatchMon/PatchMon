package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	ssgBaseURL      = "https://github.com/ComplianceAsCode/content/releases/download"
	maxZipBytes     = 1 << 30
	maxDatastream   = 128 << 20
	maxChecksumFile = 4 << 10
)

var (
	ssgPinVersionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	sha512Re        = regexp.MustCompile(`^[0-9a-f]{128}$`)
	datastreamRe    = regexp.MustCompile(`^ssg-[a-z0-9]+-ds\.xml$`)
)

func ssgFetch(args []string) error {
	fs := flag.NewFlagSet("ssg-fetch", flag.ContinueOnError)
	version := fs.String("version", "", "ComplianceAsCode release, X.Y.Z")
	pinned := fs.String("sha512", "", "sha512 the release zip must have")
	dest := fs.String("dest", "", "new directory for the datastreams")
	base := fs.String("base-url", ssgBaseURL, "release download base URL")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || !ssgPinVersionRe.MatchString(*version) || !sha512Re.MatchString(*pinned) || *dest == "" {
		return errors.New("ssg-fetch needs --version X.Y.Z, --sha512 <128 hex> and --dest")
	}
	client := &http.Client{Timeout: 10 * time.Minute}
	name := "scap-security-guide-" + *version + ".zip"
	url := strings.TrimSuffix(*base, "/") + "/v" + *version + "/" + name
	sumFile, err := download(client, url+".sha512", maxChecksumFile)
	if err != nil {
		return err
	}
	published, _, _ := strings.Cut(strings.TrimSpace(string(sumFile)), " ")
	if !sha512Re.MatchString(published) {
		return fmt.Errorf("%s.sha512 does not hold a sha512", name)
	}
	data, err := download(client, url, maxZipBytes)
	if err != nil {
		return err
	}
	got := sha512.Sum512(data)
	if hex.EncodeToString(got[:]) != published {
		return fmt.Errorf("%s does not match the sha512 ComplianceAsCode published", name)
	}
	if hex.EncodeToString(got[:]) != *pinned {
		return fmt.Errorf("%s does not match the pinned sha512", name)
	}
	if err := extractDatastreams(data, *dest); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	zipSum := sha256.Sum256(data)
	if err := writeNew(filepath.Join(*dest, ".ssg-version"), []byte(*version+"\n")); err != nil {
		return err
	}
	if err := writeNew(filepath.Join(*dest, ".ssg-source"), []byte(name+" sha256 "+hex.EncodeToString(zipSum[:])+"\n")); err != nil {
		return err
	}
	fmt.Println(*version)
	return nil
}

func download(client *http.Client, url string, limit int64) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", url, limit)
	}
	return data, nil
}

func extractDatastreams(data []byte, dest string) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		mode := f.Mode()
		if !mode.IsRegular() && !mode.IsDir() {
			return fmt.Errorf("contains %s, which is not a regular file or directory", f.Name)
		}
	}
	if err := os.Mkdir(dest, 0o755); err != nil {
		return err
	}
	count := 0
	for _, f := range zr.File {
		base := path.Base(f.Name)
		if f.Mode().IsDir() || !datastreamRe.MatchString(base) {
			continue
		}
		if f.UncompressedSize64 > maxDatastream {
			return fmt.Errorf("%s is larger than %d bytes", f.Name, maxDatastream)
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		content, err := io.ReadAll(io.LimitReader(rc, maxDatastream+1))
		_ = rc.Close()
		if err != nil {
			return err
		}
		if len(content) > maxDatastream {
			return fmt.Errorf("%s is larger than %d bytes", f.Name, maxDatastream)
		}
		if !bytes.HasPrefix(content, []byte("<?xml")) {
			return fmt.Errorf("%s is not an XML file", f.Name)
		}
		if err := writeNew(filepath.Join(dest, base), content); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		count++
	}
	if count == 0 {
		return errors.New("contains no datastreams")
	}
	return nil
}

func writeNew(p string, data []byte) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
