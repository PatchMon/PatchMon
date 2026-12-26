//go:build !windows

package compliance

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

type fakeSSGServer struct {
	version   string
	content   []byte
	signature string
}

func (f *fakeSSGServer) GetSSGVersion(context.Context) (string, []string, error) {
	return f.version, []string{testSSG, "ssg-ubuntu2204-ds.xml"}, nil
}

func (f *fakeSSGServer) DownloadSSGContent(_ context.Context, _, dest string) error {
	return os.WriteFile(dest, f.content, 0o600)
}

func (f *fakeSSGServer) SSGSignature(string) string { return f.signature }

func TestAgentWithoutTheHelperInstallsOnlySignedContent(t *testing.T) {
	SetPrivilegedOps(nil)
	SetLocalPolicyCheck(nil)
	content := []byte("<?xml version=\"1.0\"?><x/>")
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	for name, tc := range map[string]struct {
		change  func(*fakeSSGServer)
		os      string
		refusal string
	}{
		"signed":                    {change: func(*fakeSSGServer) {}},
		"no signature":              {change: func(f *fakeSSGServer) { f.signature = "" }, refusal: "sent no signature"},
		"changed content":           {change: func(f *fakeSSGServer) { f.content = []byte("<other/>") }, refusal: "does not match the signed"},
		"changed signature":         {change: func(f *fakeSSGServer) { f.signature = strings.Replace(f.signature, "signature: ", "signature: AA", 1) }, refusal: "refused"},
		"signed as another version": {change: func(f *fakeSSGServer) { f.version = "0.1.99" }, refusal: "signature is for"},
		"signed as another file":    {change: func(*fakeSSGServer) {}, os: "22.04", refusal: "signature is for"},
	} {
		t.Run(name, func(t *testing.T) {
			_, sig := signedStage(t, content)
			server := &fakeSSGServer{version: "0.1.79", content: content, signature: sig}
			tc.change(server)
			version := tc.os
			if version == "" {
				version = "24.04"
			}
			s := &OpenSCAPScanner{logger: logger, osInfo: models.ComplianceOSInfo{Name: "ubuntu", Version: version, Family: "debian"}}
			err := s.UpgradeSSGContentFromServer(server, "")
			installed, _ := filepath.Glob(filepath.Join(helperContentDir, "*.xml"))
			if tc.refusal != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refusal) {
					t.Fatalf("err = %v, want %q", err, tc.refusal)
				}
				if len(installed) != 0 || helperSSGVersion() != "" {
					t.Fatalf("refused content was put in place: %v", installed)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(installed) != 1 || contentTrusted(installed[0]) != nil || helperSSGVersion() != "0.1.79" {
				t.Fatalf("installed %v, version %q", installed, helperSSGVersion())
			}
			if got := s.getContentFile(); got != installed[0] {
				t.Fatalf("scans use %q, not the signed content", got)
			}
		})
	}
}
