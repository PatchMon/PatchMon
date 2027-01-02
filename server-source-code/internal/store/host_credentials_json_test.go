package store

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func TestHostJSONOmitsCredentialsAndInternalFields(t *testing.T) {
	const apiID = "patchmon_0123456789abcdef"
	const apiKeyHash = "$2a$10$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234"
	const internal = "internal-marker"
	v := internal
	now := time.Now()
	host := models.Host{
		ID: "h1", FriendlyName: "web-1", ApiID: apiID, ApiKey: apiKeyHash,
		MachineID: &v, IdentityFingerprint: &v, IdentityPrevFingerprint: &v,
		IdentityFingerprintChangedAt: &now, IdentityConflictAt: &now,
		EnrolmentTokenID: &v, EnrolmentMachineID: &v,
		PackagesHash: &v, ReposHash: &v, InterfacesHash: &v, HostnameHash: &v, DockerHash: &v, ComplianceHash: &v,
	}

	cases := map[string]any{
		"models.Host":      host,
		"*models.Host":     &host,
		"[]models.Host":    []models.Host{host},
		"HostDockerDetail": HostDockerDetail{Host: host},
	}
	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			out := string(b)
			if !strings.Contains(out, `"FriendlyName":"web-1"`) {
				t.Fatalf("host not serialised: %s", out)
			}
			for _, banned := range []string{
				"ApiKey", "ApiID", "api_key", "api_id", "$2a$", apiID, internal,
				"MachineID", "IdentityFingerprint", "IdentityPrevFingerprint", "IdentityFingerprintChangedAt",
				"IdentityConflictAt", "EnrolmentTokenID", "EnrolmentMachineID",
				"PackagesHash", "ReposHash", "InterfacesHash", "HostnameHash", "DockerHash", "ComplianceHash",
			} {
				if strings.Contains(out, banned) {
					t.Errorf("response contains %q: %s", banned, out)
				}
			}
		})
	}
}
