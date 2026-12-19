package license

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestNormaliseLicenceKeyMatchesTheLicenceServer(t *testing.T) {
	const want = "PMK1ABCDEFGHJKMNPQRSTVWXYZ0123456789"
	for _, in := range []string{
		"PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-6789",
		"pmk1-abcd-efgh-jkmn-pqrs-tvwx-yz01-2345-6789",
		"PMK1 ABCD EFGH JKMN PQRS TVWX YZOI 2345 6789",
		"PMK1\tABCDEFGHJKMNPQRSTVWXYZOL23456789",
		"ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-6789",
	} {
		if got, ok := normaliseLicenceKey(in); !ok || got != want {
			t.Errorf("%q: got %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "PMK1-ABCD", "PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-678U", "PMK2-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-6789"} {
		if _, ok := normaliseLicenceKey(in); ok {
			t.Errorf("%q normalised", in)
		}
	}
	if !sameLicenceKey("pmk1-abcd-efgh-jkmn-pqrs-tvwx-yzol-2345-6789", "PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-6789") {
		t.Error("spellings of one key differ")
	}
	if sameLicenceKey("PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-6789", "PMK1-ZZZZ-EFGH-JKMN-PQRS-TVWX-YZ01-2345-1111") {
		t.Error("different keys match")
	}
}

func TestProvisionLockErrorsMapToPlatformCodes(t *testing.T) {
	if fe, ok := provisionLockErr(store.ErrProvisionBusy).(*FlowError); !ok || fe.Status != 409 || fe.Code != "provision_in_progress" {
		t.Fatalf("busy: %v", fe)
	}
	if fe, ok := provisionLockErr(store.ErrProvisionPoolTooSmall).(*FlowError); !ok || fe.Status != 503 || fe.Code != "db_error" {
		t.Fatalf("pool: %v", fe)
	}
}
