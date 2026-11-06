// Command patchmon-sign creates release signing keys and signs agent binaries.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"patchmon-agent/internal/release"
)

const keyEnv = "PATCHMON_AGENT_SIGNING_KEY"

const usage = `usage:
  patchmon-sign keygen <private-key-file>   write a new seed (0600) and print the public key
  patchmon-sign sign --version V [--os O --arch A] <binary>...
                                            sign with the base64 seed in $` + keyEnv + `
  patchmon-sign verify --key <public-b64> <binary>...`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = keygen(os.Args[2:])
	case "sign":
		err = sign(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "patchmon-sign:", err)
		os.Exit(1)
	}
}

func keygen(args []string) error {
	if len(args) != 1 {
		return errors.New("keygen takes the private key file path")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(args[0], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(f, base64.StdEncoding.EncodeToString(priv.Seed())); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Println(release.EncodePublicKey(pub))
	return nil
}

func targetFromName(path string) (string, string, bool) {
	name := strings.TrimSuffix(filepath.Base(path), ".exe")
	rest, ok := strings.CutPrefix(name, "patchmon-agent-")
	if !ok {
		return "", "", false
	}
	goos, goarch, ok := strings.Cut(rest, "-")
	return goos, goarch, ok && goos != "" && goarch != ""
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sign(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	version := fs.String("version", "", "release version")
	goos := fs.String("os", "", "target OS (default: from the file name)")
	goarch := fs.String("arch", "", "target architecture (default: from the file name)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *version == "" || fs.NArg() == 0 {
		return errors.New("sign needs --version and at least one binary")
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv(keyEnv)))
	if err != nil || len(seed) == 0 {
		return fmt.Errorf("%s is not set to a base64 signing key", keyEnv)
	}
	for _, bin := range fs.Args() {
		o, a := *goos, *goarch
		if o == "" || a == "" {
			no, na, ok := targetFromName(bin)
			if !ok {
				return fmt.Errorf("%s: pass --os and --arch, the name is not patchmon-agent-<os>-<arch>", bin)
			}
			o, a = no, na
		}
		sum, err := fileSHA256(bin)
		if err != nil {
			return err
		}
		s, err := release.Sign(seed, o, a, *version, sum)
		if err != nil {
			return fmt.Errorf("%s: %w", bin, err)
		}
		if err := os.WriteFile(bin+".sig", s.Marshal(), 0o644); err != nil {
			return err
		}
		fmt.Printf("signed %s (%s/%s %s)\n", bin, o, a, *version)
	}
	return nil
}

func verify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	key := fs.String("key", "", "base64 public key")
	if err := fs.Parse(args); err != nil {
		return err
	}
	pub, err := release.ParsePublicKey(*key)
	if err != nil {
		return err
	}
	for _, bin := range fs.Args() {
		data, err := os.ReadFile(bin + ".sig")
		if err != nil {
			return err
		}
		s, err := release.Parse(data)
		if err != nil {
			return fmt.Errorf("%s: %w", bin, err)
		}
		sum, err := fileSHA256(bin)
		if err != nil {
			return err
		}
		if sum != s.SHA256 {
			return fmt.Errorf("%s: sha256 does not match its signature", bin)
		}
		if err := s.Verify([]ed25519.PublicKey{pub}); err != nil {
			return fmt.Errorf("%s: %w", bin, err)
		}
		fmt.Printf("ok %s (%s/%s %s)\n", bin, s.OS, s.Arch, s.Version)
	}
	return nil
}
