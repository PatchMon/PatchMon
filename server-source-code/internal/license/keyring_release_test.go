//go:build !eedev

package license

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

const onlinePublicKey = "6GCqAN4SdSuZ2DqRicrgtVGcF+7Ty9qBD/wjjMDpSys="

var (
	reOfflineKid   = regexp.MustCompile(`^off-20[0-9]{2}[a-z]$`)
	reOfflineLine  = regexp.MustCompile(`(?m)^[[:space:]]*\{Kid: "[^"]+", Class: licfmt\.ClassOffline, PublicKey: mustKey\("[A-Za-z0-9+/]{43}="\)\},$`)
	reNotAvailable = regexp.MustCompile(`(?i)offline licen[cs]e(s| files) (are not|aren't) available|once offline licences are available`)
)

func TestReleaseBuildTrustsOnlyReleaseKeys(t *testing.T) {
	kr, err := CompiledKeyring()
	if err != nil {
		t.Fatal(err)
	}
	if len(kr) != 1+len(offlineKeys) {
		t.Errorf("%d trusted keys, want the online key and %d offline keys", len(kr), len(offlineKeys))
	}
	if k := kr["on-2026a"]; k.Class != licfmt.ClassOnline || base64.StdEncoding.EncodeToString(k.PublicKey) != onlinePublicKey {
		t.Errorf("online key %+v", k)
	}
	kidOf := map[string]string{}
	for kid, k := range kr {
		public := base64.StdEncoding.EncodeToString(k.PublicKey)
		if other, dup := kidOf[public]; dup {
			t.Errorf("%s and %s are the same key", kid, other)
		}
		kidOf[public] = kid
		if kid != "on-2026a" && (k.Class != licfmt.ClassOffline || !reOfflineKid.MatchString(kid)) {
			t.Errorf("%s (%s) is not a release key", kid, k.Class)
		}
	}
}

func TestReleaseBuildHasBothOfflineKeysOrNone(t *testing.T) {
	if n := len(offlineKeys); n != 0 && n < 2 {
		t.Errorf("%d offline key: add the active and the standby key together", n)
	}
	src, err := os.ReadFile("keyring.go")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(reOfflineLine.FindAll(src, -1)); n != len(offlineKeys) {
		t.Errorf("sign-release.sh finds %d offline keys in keyring.go, the build has %d", n, len(offlineKeys))
	}
}

func TestReleaseKeysVerifyTheirSamples(t *testing.T) {
	const dir = "testdata/offline-samples"
	files, err := filepath.Glob(dir + "/*.pmlic")
	if err != nil || len(files) != len(offlineKeys) {
		t.Errorf("%d signed samples in %s, want one per offline key (%d) %v", len(files), dir, len(offlineKeys), err)
	}
	kr, err := CompiledKeyring()
	if err != nil {
		t.Fatal(err)
	}
	opts := licfmt.Options{InstallID: "00000000-0000-4000-8000-000000000000", Now: time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)}
	for _, k := range offlineKeys {
		sample, err := os.ReadFile(filepath.Join(dir, k.Kid+".pmlic"))
		if err != nil {
			t.Error(err)
			continue
		}
		res, err := licfmt.Verify(strings.TrimSpace(string(sample)), kr, opts)
		if err != nil || res.Kid != k.Kid {
			t.Errorf("the sample signed with %s does not verify with the public key in this build: %v", k.Kid, err)
		}
	}
}

func TestReleaseGuidesSayWhetherOfflineFilesWork(t *testing.T) {
	for _, guide := range []string{"patchmon-admin-guide.md", "patchmon-operator-guide.md"} {
		text, err := os.ReadFile("../../../docs/" + guide)
		if err != nil {
			t.Fatal(err)
		}
		notYet := reNotAvailable.Match(text)
		switch {
		case len(offlineKeys) == 0 && !notYet:
			t.Errorf("%s offers offline licence files, but this build has no key for them", guide)
		case len(offlineKeys) > 0 && notYet:
			t.Errorf("%s still says that offline licence files are not available", guide)
		}
	}
}
