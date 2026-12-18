package license

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

type FakeLicenceServer = fakeLicenceServer

func NewFakeLicenceServer(t *testing.T) (*FakeLicenceServer, licfmt.Keyring) {
	t.Helper()
	kr, priv := testKey(t)
	return newFakeLicenceServer(t, priv), kr
}

func (f *fakeLicenceServer) SetInactive(reason string) { f.inactive.Store(reason) }

func LocalTestConfig(serverURL string) Config {
	return Config{ServerURL: serverURL, Online: true, AdminMode: true, MultiContext: true, allowLocalHTTP: true}
}

func RegisterEEForTest(t *testing.T) { registerEE(t) }
