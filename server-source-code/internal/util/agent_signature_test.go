package util

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func signatureText(goos, arch, version, hash string) string {
	return fmt.Sprintf("patchmon-agent-signature-v1\nchannel: release\ntrack: stable\nos: %s\narch: %s\nversion: %s\nsha256: %s\nsignature: AAAA\n",
		goos, arch, version, hash)
}

func fileHash(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func agentVersionAt(t *testing.T, path string) string {
	t.Helper()
	info, err := GetAgentBinaryInfo(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if want := fileHash(t, path); info.Hash != want {
		t.Errorf("hash = %s, want %s", info.Hash, want)
	}
	return info.Version
}

func TestGetAgentBinaryInfo_TrimpathBuildReadsItsSignature(t *testing.T) {
	path := buildFixtureAgent(t, "windows", "arm64", "2.2.0", "-trimpath")
	if got := agentVersionAt(t, path); got != "" {
		t.Fatalf("version without a signature = %q, want none", got)
	}
	writeFile(t, path+".sig", signatureText("windows", "arm64", "2.2.0", fileHash(t, path)))
	if got := agentVersionAt(t, path); got != "2.2.0" {
		t.Errorf("version once the signature arrived = %q, want 2.2.0", got)
	}
	if err := os.Remove(path + ".sig"); err != nil {
		t.Fatal(err)
	}
	if got := agentVersionAt(t, path); got != "" {
		t.Errorf("version once the signature was removed = %q, want none", got)
	}
}

func TestGetAgentBinaryInfo_SignatureThatDoesNotFit(t *testing.T) {
	const name = "patchmon-agent-freebsd-arm64"
	content := "not an executable"
	sum := sha256.Sum256([]byte(content))
	hash := hex.EncodeToString(sum[:])
	good := signatureText("freebsd", "arm64", "2.2.0", hash)

	tests := map[string]struct{ file, sig, want string }{
		"fits":              {name, good, "2.2.0"},
		"pre-release":       {name, signatureText("freebsd", "arm64", "2.2.0-rc.4", hash), "2.2.0-rc.4"},
		"other hash":        {name, signatureText("freebsd", "arm64", "2.2.0", strings.Repeat("0", 64)), ""},
		"no hash":           {name, signatureText("freebsd", "arm64", "2.2.0", ""), ""},
		"other os":          {name, signatureText("linux", "arm64", "2.2.0", hash), ""},
		"other arch":        {name, signatureText("freebsd", "amd64", "2.2.0", hash), ""},
		"invalid version":   {name, signatureText("freebsd", "arm64", "2.2.0; rm", hash), ""},
		"path as version":   {name, signatureText("freebsd", "arm64", "../2.2.0", hash), ""},
		"field given twice": {name, good + "version: 9.9.9\n", ""},
		"line without key":  {name, good + "junk\n", ""},
		"other header":      {name, strings.Replace(good, "-v1", "-v2", 1), ""},
		"empty":             {name, "", ""},
		"huge":              {name, good + strings.Repeat("\n", MaxSignatureFileBytes), ""},
		"unknown file name": {"patchmon-agent-other", good, ""},
	}
	for label, tt := range tests {
		t.Run(label, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tt.file)
			writeFile(t, path, content)
			writeFile(t, path+".sig", tt.sig)
			if got := agentVersionAt(t, path); got != tt.want {
				t.Errorf("version = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGetAgentBinaryInfo_SignatureThatIsALinkIsIgnored(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "patchmon-agent-freebsd-386")
	writeFile(t, path, "agent")
	writeFile(t, filepath.Join(dir, "elsewhere"), signatureText("freebsd", "386", "2.2.0", fileHash(t, path)))
	if err := os.Symlink("elsewhere", path+".sig"); err != nil {
		t.Skip(err)
	}
	if got := agentVersionAt(t, path); got != "" {
		t.Errorf("version = %q, want none", got)
	}
}

func TestGetAgentBinaryInfo_StaleSignatureFallsBackToBuildInfo(t *testing.T) {
	path := buildFixtureAgent(t, "linux", foreignArch(), "2.2.0")
	writeFile(t, path+".sig", signatureText("linux", foreignArch(), "2.1.55", strings.Repeat("a", 64)))
	if got := agentVersionAt(t, path); got != "2.2.0" {
		t.Errorf("version = %q, want 2.2.0 from the build info", got)
	}
}

func TestGetAgentBinaryInfo_ReplacedBinaryNeedsItsOwnSignature(t *testing.T) {
	path := filepath.Join(t.TempDir(), "patchmon-agent-darwin-arm64")
	writeFile(t, path, "old agent")
	writeFile(t, path+".sig", signatureText("darwin", "arm64", "2.1.55", fileHash(t, path)))
	if got := agentVersionAt(t, path); got != "2.1.55" {
		t.Fatalf("version = %q, want 2.1.55", got)
	}
	writeFile(t, path, "the new agent")
	if got := agentVersionAt(t, path); got != "" {
		t.Errorf("new binary with the old signature: version = %q, want none", got)
	}
	writeFile(t, path+".sig", signatureText("darwin", "arm64", "2.2.0", fileHash(t, path)))
	later := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path+".sig", later, later); err != nil {
		t.Fatal(err)
	}
	if got := agentVersionAt(t, path); got != "2.2.0" {
		t.Errorf("new binary with its signature: version = %q, want 2.2.0", got)
	}
}

func TestUnfitSignatureIsLoggedOnce(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	path := filepath.Join(t.TempDir(), "patchmon-agent-linux-arm")
	writeFile(t, path, "agent")
	writeFile(t, path+".sig", "junk")
	for range 3 {
		versionFromSignature(path, fileHash(t, path), signatureStamp(path))
	}
	if got := strings.Count(logs.String(), "does not fit"); got != 1 {
		t.Errorf("logged %d times, want 1:\n%s", got, logs.String())
	}
}

func signedAgentDir(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	for _, target := range SupportedAgentTargets() {
		goos, arch, _ := strings.Cut(target, "-")
		name, _ := AgentBinaryName(goos, arch)
		path := filepath.Join(dir, name)
		writeFile(t, path, "agent for "+target)
		writeFile(t, path+".sig", signatureText(goos, arch, version, fileHash(t, path)))
	}
	return dir
}

func TestAgentFilesCommand(t *testing.T) {
	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := AgentFilesCommand(args, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	remove := func(t *testing.T, dir string, names ...string) {
		t.Helper()
		for _, name := range names {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}

	dir := signedAgentDir(t, "2.2.0")
	code, out, errs := run("2.2.0", dir)
	if code != 0 || strings.Count(out, "\n") != 12 {
		t.Fatalf("complete set: code %d, output %q, errors %q", code, out, errs)
	}
	if line := fileHash(t, filepath.Join(dir, "patchmon-agent-windows-amd64.exe")) + "  patchmon-agent-windows-amd64.exe\n"; !strings.Contains(out, line) {
		t.Errorf("output has no line %q:\n%s", line, out)
	}
	if code, _, errs := run("2.2.1", dir); code != 1 || strings.Count(errs, "\n") != 12 {
		t.Errorf("other version: code %d, errors %q", code, errs)
	}

	remove(t, dir, "patchmon-agent-windows-arm64.exe.sig")
	if code, _, errs := run("2.2.0", dir); code != 1 || !strings.Contains(errs, "windows-arm64") || strings.Contains(errs, "linux") {
		t.Errorf("one agent without a version: code %d, errors %q", code, errs)
	}

	dir = signedAgentDir(t, "2.2.0")
	remove(t, dir, "patchmon-agent-darwin-amd64", "patchmon-agent-darwin-arm64")
	if code, _, _ := run("2.2.0", dir); code != 1 {
		t.Errorf("without macOS agents: code %d, want 1", code)
	}
	if code, out, errs := run("--without-macos", "2.2.0", dir); code != 0 || strings.Count(out, "\n") != 10 {
		t.Errorf("--without-macos: code %d, output %q, errors %q", code, out, errs)
	}
	remove(t, dir, "patchmon-agent-linux-386")
	if code, _, _ := run("--without-macos", "2.2.0", dir); code != 1 {
		t.Errorf("--without-macos with a missing Linux agent: code %d, want 1", code)
	}

	for _, args := range [][]string{nil, {"--without-macos"}, {"2.2.0", dir, "more"}} {
		if code, _, _ := run(args...); code != 2 {
			t.Errorf("run(%q) = %d, want 2", args, code)
		}
	}
	if code, _, _ := run("latest", dir); code != 1 {
		t.Errorf("not a version: code %d, want 1", code)
	}
}

func embedSignature(t *testing.T, name, text string) {
	t.Helper()
	previous := embeddedSignature
	embeddedSignature = func(n string) string {
		if n == name {
			return text
		}
		return ""
	}
	t.Cleanup(func() { embeddedSignature = previous })
}

func TestAgentSignature_EmbeddedStandsInForAMissingFile(t *testing.T) {
	path := buildFixtureAgent(t, "windows", "arm64", "2.2.0", "-trimpath")
	hash := fileHash(t, path)
	embedded := signatureText("windows", "arm64", "2.2.0", hash)
	embedSignature(t, "patchmon-agent-windows-arm64.exe", embedded)

	if got := agentVersionAt(t, path); got != "2.2.0" {
		t.Errorf("version = %q, want 2.2.0", got)
	}
	if got := AgentSignature(path, hash); got != embedded {
		t.Errorf("signature = %q, want the embedded one", got)
	}

	onDisk := signatureText("windows", "arm64", "2.2.1", hash)
	writeFile(t, path+".sig", onDisk)
	if got := AgentSignature(path, hash); got != onDisk {
		t.Errorf("signature = %q, want the file", got)
	}
	if got := agentVersionAt(t, path); got != "2.2.1" {
		t.Errorf("version = %q, want the file's 2.2.1", got)
	}

	for label, unfit := range map[string]string{
		"older release": signatureText("windows", "arm64", "2.1.55", strings.Repeat("a", 64)),
		"other os":      signatureText("linux", "arm64", "2.2.0", hash),
		"junk":          "junk",
		"empty":         "",
		"huge":          onDisk + strings.Repeat("\n", MaxSignatureFileBytes),
	} {
		writeFile(t, path+".sig", unfit)
		if got := AgentSignature(path, hash); got != embedded {
			t.Errorf("%s: signature = %q, want the embedded one", label, got)
		}
		if got := agentVersionAt(t, path); got != "2.2.0" {
			t.Errorf("%s: version = %q, want the embedded 2.2.0", label, got)
		}
	}
}

func TestAgentSignature_NothingFits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "patchmon-agent-linux-386")
	writeFile(t, path, "agent")
	old := signatureText("linux", "386", "2.1.55", strings.Repeat("a", 64))
	writeFile(t, path+".sig", old)
	embedSignature(t, "patchmon-agent-linux-386", signatureText("linux", "386", "2.2.0", strings.Repeat("b", 64)))
	if got := AgentSignature(path, fileHash(t, path)); got != old {
		t.Errorf("signature = %q, want the file as it is", got)
	}
	if got := agentVersionAt(t, path); got != "" {
		t.Errorf("version = %q, want none", got)
	}
}

func TestAgentSignature_EmbeddedMustNameExactlyThisBinary(t *testing.T) {
	const name = "patchmon-agent-freebsd-amd64"
	content := "agent"
	sum := sha256.Sum256([]byte(content))
	hash := hex.EncodeToString(sum[:])
	for label, text := range map[string]string{
		"none":          "",
		"other hash":    signatureText("freebsd", "amd64", "2.2.0", strings.Repeat("0", 64)),
		"other os":      signatureText("linux", "amd64", "2.2.0", hash),
		"other arch":    signatureText("freebsd", "arm64", "2.2.0", hash),
		"other version": signatureText("freebsd", "amd64", "latest", hash),
	} {
		t.Run(label, func(t *testing.T) {
			embedSignature(t, name, text)
			path := filepath.Join(t.TempDir(), name)
			writeFile(t, path, content)
			if got := AgentSignature(path, hash); got != "" {
				t.Errorf("signature = %q, want none", got)
			}
			if got := agentVersionAt(t, path); got != "" {
				t.Errorf("version = %q, want none", got)
			}
		})
	}
}

func TestEmbeddedSignature_UnknownNames(t *testing.T) {
	for _, name := range []string{"", ".", "..", "../signature_file.go", "patchmon-agent-plan9-amd64", "/etc/passwd"} {
		if got := embeddedSignature(name); got != "" {
			t.Errorf("embeddedSignature(%q) = %q, want none", name, got)
		}
	}
}
