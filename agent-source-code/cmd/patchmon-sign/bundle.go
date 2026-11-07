package main

import (
	"crypto/ed25519"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"patchmon-agent/internal/release"
)

func rootKeys(args []string) error {
	if len(args) != 0 {
		return errors.New("root-keys takes no arguments")
	}
	for _, k := range release.RootKeys() {
		fmt.Println(k)
	}
	return nil
}

func makeBundle(args []string) error {
	fs := flag.NewFlagSet("bundle", flag.ContinueOnError)
	keyFile := fs.String("key-file", "", "file holding the base64 root seed")
	previous := fs.String("previous", "", "the last bundle issued; from the same root the new serial is one higher")
	serial := fs.Uint64("serial", 0, "serial for the first bundle, or the first from a new root after --previous (default 1)")
	chain := fs.String("chain", "", "release, edge or preview; required for the first bundle, and must match --previous")
	out := fs.String("out", "", "file to write")
	newRoot := fs.Bool("new-root", false, "start a new root's history from --previous, which another trusted root signed")
	var endorse, revoke, roots keyList
	fs.Var(&roots, "root", "with --new-root: base64 root public key that signed --previous (repeatable); default RootKeys")
	fs.Var(&endorse, "endorse", "track:key[:min-version] (repeatable)")
	fs.Var(&revoke, "revoke", "key (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *keyFile == "" || *out == "" || fs.NArg() != 0 {
		return errors.New("bundle needs --key-file and --out")
	}
	seed, err := loadSeed(*keyFile)
	if err != nil {
		return err
	}
	b := release.Bundle{Chain: *chain, Serial: *serial, Issued: time.Now()}
	var prevStatements []release.Statement
	pub, _ := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	if *previous != "" {
		data, err := os.ReadFile(*previous)
		if err != nil {
			return err
		}
		prev, err := release.ParseBundle(data)
		if err != nil {
			return fmt.Errorf("%s: %w", *previous, err)
		}
		if *chain != "" && *chain != prev.Chain {
			return fmt.Errorf("%s is on the %s chain, not %s", *previous, prev.Chain, *chain)
		}
		b.Chain = prev.Chain
		prevStatements = prev.Statements
		if prev.VerifyRoot([]ed25519.PublicKey{pub}) == nil {
			if *newRoot {
				return fmt.Errorf("%s is signed by this root; --new-root is for a different root", *previous)
			}
			if *serial != 0 {
				return errors.New("--serial is only for a first bundle or the first from a new root; --previous from the same root adds one")
			}
			if prev.Serial == ^uint64(0) {
				return errors.New("the previous bundle is at the highest serial; rotate the root")
			}
			b.Serial = prev.Serial + 1
		} else {
			if !*newRoot {
				return fmt.Errorf("%s is signed by another root; pass --new-root to start this root's history from it", *previous)
			}
			trusted := release.RootPublicKeys()
			if len(roots) > 0 {
				trusted = nil
				for _, r := range roots {
					k, err := release.ParsePublicKey(r)
					if err != nil {
						return err
					}
					trusted = append(trusted, k)
				}
			}
			if err := prev.VerifyRoot(trusted); err != nil {
				return fmt.Errorf("%s: %w", *previous, err)
			}
			if b.Serial == 0 {
				b.Serial = 1
			}
		}
	}
	if b.Serial == 0 || b.Chain == "" {
		return errors.New("pass --previous, or --chain and --serial for the first bundle")
	}
	if *newRoot && *previous == "" {
		return errors.New("--new-root needs --previous")
	}
	if len(roots) > 0 && !*newRoot {
		return errors.New("--root is only for --new-root")
	}
	if (*previous == "" || *serial != 0) && b.Serial > release.MaxSerialStep {
		return fmt.Errorf("a first bundle's serial may not be above %d", release.MaxSerialStep)
	}
	var add []release.Statement
	for _, e := range endorse {
		f := strings.Split(e, ":")
		if len(f) < 2 || len(f) > 3 {
			return fmt.Errorf("--endorse %q is not track:key[:min-version]", e)
		}
		s := release.Statement{Op: release.OpEndorse, Track: f[0], Key: f[1]}
		if len(f) == 3 {
			s.MinVersion = f[2]
		}
		add = append(add, s)
	}
	for _, k := range revoke {
		add = append(add, release.Statement{Op: release.OpRevoke, Key: k})
	}
	if b.Statements, err = release.Extend(prevStatements, add); err != nil {
		return err
	}
	signed, err := release.SignBundle(seed, b)
	if err != nil {
		return err
	}
	if err := writeNewAtomic(*out, signed.Marshal(), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s: %s chain, serial %d, %d statements, signed by root %s\n", *out, signed.Chain, signed.Serial, len(signed.Statements), release.Fingerprint(pub))
	return nil
}

func verifyBundle(args []string) error {
	fs := flag.NewFlagSet("verify-bundle", flag.ContinueOnError)
	var roots keyList
	fs.Var(&roots, "root", "base64 root public key (repeatable); default RootKeys")
	releaseOnly := fs.Bool("release", false, "require the release chain, as a bundle shipped with a release must")
	covers := fs.String("covers", "", "an earlier bundle whose statements this one must keep")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("verify-bundle takes one bundle file")
	}
	keys := release.RootPublicKeys()
	if len(roots) > 0 {
		keys = nil
		for _, r := range roots {
			k, err := release.ParsePublicKey(r)
			if err != nil {
				return err
			}
			keys = append(keys, k)
		}
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	b, err := release.ParseBundle(data)
	if err != nil {
		return err
	}
	if err := b.VerifyRoot(keys); err != nil {
		return err
	}
	if *releaseOnly {
		if err := b.ReleaseSafe(); err != nil {
			return err
		}
	}
	if *covers != "" {
		data, err := os.ReadFile(*covers)
		if err != nil {
			return err
		}
		prev, err := release.ParseBundle(data)
		if err != nil {
			return fmt.Errorf("%s: %w", *covers, err)
		}
		prevRoot, err := prev.SignedBy(keys)
		if err != nil {
			return fmt.Errorf("%s: %w", *covers, err)
		}
		root, _ := b.SignedBy(keys)
		if root.Equal(prevRoot) {
			err = b.Covers(prev)
		} else {
			err = b.CoversAcrossRoots(prev)
		}
		if err != nil {
			return err
		}
	}
	fmt.Printf("ok %s chain serial %d issued %s\n", b.Chain, b.Serial, b.Issued.UTC().Format(time.RFC3339))
	for _, s := range b.Statements {
		if s.Op == release.OpEndorse {
			fmt.Printf("endorse %s %s %s\n", s.Track, s.Key, s.MinVersion)
		} else {
			fmt.Printf("revoke %s\n", s.Key)
		}
	}
	return nil
}

// writeNewAtomic writes p in full or not at all, and refuses to replace an existing file.
func writeNewAtomic(p string, data []byte, perm os.FileMode) error {
	if _, err := os.Lstat(p); err == nil {
		return fmt.Errorf("%s already exists", p)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), p); err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	return os.Rename(tmp.Name(), p)
}
