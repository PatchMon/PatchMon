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
  patchmon-sign sign [--key-file F] --channel release|edge|preview --version V [--os O --arch A] <binary>...
                                            sign with the base64 seed in F, or in $` + keyEnv + ` without --key-file
  patchmon-sign sign-ssg [--key-file F] --channel release|edge|preview --version V <datastream>...
                                            sign SCAP datastreams with the same key
  patchmon-sign verify --channel release|edge|preview (--key <public-b64> [--key ...] | --production) <file>...
                                            each file must verify against one of the keys
  patchmon-sign public-key [--key-file F]   print the public key of the seed
  patchmon-sign production-keys             print the ProductionKeys compiled into this tool
  patchmon-sign ssg-fetch --version X.Y.Z --sha512 HEX --dest DIR
                                            download, check and unpack ComplianceAsCode datastreams
  patchmon-sign root-keygen <seed-file>     write a new root seed (0600) and print only the public key
  patchmon-sign root-keys                   print the RootKeys compiled into this tool
  patchmon-sign bundle --key-file ROOT (--previous OLD [--new-root [--root KEY]...] | --chain release|edge|preview --serial N) [--endorse track:key[:min-version]]... [--revoke key]... --out FILE
                                            write a root-signed key bundle that keeps every statement of --previous
  patchmon-sign verify-bundle [--root key]... [--release] [--covers OLD] FILE
                                            check a bundle against the given root keys, or RootKeys
  patchmon-sign key-refs <agent-source-code>
                                            refuse any use of the key lists outside their declaring files
  patchmon-sign binary-keys <agent>         print the key lists linked into an unstripped linux/amd64 agent, without running it
  patchmon-sign darwin-compare arm64|x86_64 <codesigned> <ci-stripped> <local-stripped>
                                            check the codesigned agent's __LINKEDIT and compare the two stripped agents
                                            with only the __LINKEDIT vmsize field ignored`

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
	case "sign-ssg":
		err = signSSG(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	case "public-key":
		err = publicKey(os.Args[2:])
	case "production-keys":
		err = productionKeys(os.Args[2:])
	case "ssg-fetch":
		err = ssgFetch(os.Args[2:])
	case "root-keygen":
		err = keygen(os.Args[2:])
	case "root-keys":
		err = rootKeys(os.Args[2:])
	case "bundle":
		err = makeBundle(os.Args[2:])
	case "verify-bundle":
		err = verifyBundle(os.Args[2:])
	case "key-refs":
		err = keyRefs(os.Args[2:])
	case "binary-keys":
		err = binaryKeys(os.Args[2:])
	case "darwin-compare":
		err = darwinCompare(os.Args[2:])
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

func publicKey(args []string) error {
	fs := flag.NewFlagSet("public-key", flag.ContinueOnError)
	keyFile := fs.String("key-file", "", "file holding the base64 seed")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("public-key takes no arguments")
	}
	seed, err := loadSeed(*keyFile)
	if err != nil {
		return err
	}
	if len(seed) != ed25519.SeedSize {
		return fmt.Errorf("the signing key is not a %d-byte Ed25519 seed", ed25519.SeedSize)
	}
	pub, ok := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	if !ok {
		return errors.New("could not derive the public key")
	}
	fmt.Println(release.EncodePublicKey(pub))
	return nil
}

func productionKeys(args []string) error {
	if len(args) != 0 {
		return errors.New("production-keys takes no arguments")
	}
	for _, k := range release.ProductionKeys() {
		fmt.Println(k)
	}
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
	keyFile := fs.String("key-file", "", "file holding the base64 seed")
	track := fs.String("channel", "", "signing channel: release or edge")
	version := fs.String("version", "", "release version")
	goos := fs.String("os", "", "target OS (default: from the file name)")
	goarch := fs.String("arch", "", "target architecture (default: from the file name)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *version == "" || fs.NArg() == 0 || !validTrack(*track) {
		return errors.New("sign needs --channel release|edge|preview, --version and at least one binary")
	}
	seed, err := loadSeed(*keyFile)
	if err != nil {
		return err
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
		s, err := release.Sign(seed, *track, o, a, *version, sum)
		if err != nil {
			return fmt.Errorf("%s: %w", bin, err)
		}
		if err := os.WriteFile(bin+".sig", s.Marshal(), 0o644); err != nil {
			return err
		}
		fmt.Printf("signed %s (%s/%s %s, %s)\n", bin, o, a, *version, *track)
	}
	return nil
}

func loadSeed(keyFile string) ([]byte, error) {
	raw, source := os.Getenv(keyEnv), keyEnv
	if keyFile != "" {
		data, err := os.ReadFile(keyFile)
		if err != nil {
			return nil, err
		}
		raw, source = string(data), keyFile
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil || len(seed) == 0 {
		return nil, fmt.Errorf("%s does not hold a base64 signing key", source)
	}
	return seed, nil
}

func signSSG(args []string) error {
	fs := flag.NewFlagSet("sign-ssg", flag.ContinueOnError)
	keyFile := fs.String("key-file", "", "file holding the base64 seed")
	track := fs.String("channel", "", "signing channel: release or edge")
	version := fs.String("version", "", "SCAP content version")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *version == "" || fs.NArg() == 0 || !validTrack(*track) {
		return errors.New("sign-ssg needs --channel release|edge|preview, --version and at least one datastream")
	}
	seed, err := loadSeed(*keyFile)
	if err != nil {
		return err
	}
	for _, path := range fs.Args() {
		sum, err := fileSHA256(path)
		if err != nil {
			return err
		}
		s, err := release.SignSSG(seed, *track, filepath.Base(path), *version, sum)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if err := os.WriteFile(path+".sig", s.Marshal(), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("signed %d datastreams (%s)\n", fs.NArg(), *version)
	return nil
}

type keyList []string

func (k *keyList) String() string     { return strings.Join(*k, ",") }
func (k *keyList) Set(v string) error { *k = append(*k, v); return nil }

func verify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	track := fs.String("channel", "", "signing channel the files must carry: release or edge")
	var keyArgs keyList
	fs.Var(&keyArgs, "key", "base64 public key (repeatable)")
	production := fs.Bool("production", false, "verify against the ProductionKeys compiled into this tool")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (len(keyArgs) == 0) == !*production || fs.NArg() == 0 || !validTrack(*track) {
		return errors.New("verify needs --channel release|edge|preview, either --key ... or --production, and one file")
	}
	if *production && *track != release.TrackRelease {
		return errors.New("--production only verifies the release channel")
	}
	var keys []ed25519.PublicKey
	if *production {
		keys = release.ProductionPublicKeys()
		if len(keys) == 0 {
			return errors.New("this tool was built with no ProductionKeys")
		}
	}
	for _, k := range keyArgs {
		pub, err := release.ParsePublicKey(k)
		if err != nil {
			return err
		}
		keys = append(keys, pub)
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
		if s.Kind == release.KindSSG && s.File != filepath.Base(bin) {
			return fmt.Errorf("%s: signature is for %s", bin, s.File)
		}
		if s.Track != *track {
			return fmt.Errorf("%s: signed for the %s channel, not %s", bin, s.Track, *track)
		}
		if err := s.Verify(release.Trust{Release: keys, Edge: keys, Preview: keys}); err != nil {
			return fmt.Errorf("%s: %w", bin, err)
		}
		fmt.Printf("ok %s (%s %s, %s)\n", bin, s.Kind, s.Version, s.Track)
	}
	return nil
}

func validTrack(t string) bool {
	return t == release.TrackRelease || t == release.TrackEdge || t == release.TrackPreview
}
