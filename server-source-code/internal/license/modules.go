package license

import (
	"context"
	"slices"
	"sync"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// ModuleInfo describes a module the server knows.
type ModuleInfo struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	EE          bool   `json:"ee"`
}

// LimitInfo describes a licence limit and how this server measures it.
type LimitInfo struct {
	Key      string
	Label    string
	Module   string
	Usage    func(ctx context.Context, tx store.SeatTx) (int, error)
	Consumes func(h *models.Host) bool
	Mark     func(ctx context.Context, tx store.SeatTx, hostID string) error
	Pooled   bool
	Flag     bool
	// External limits are enforced by their module, never at host enrolment.
	External bool
	Combined *CombinedLimit
	Alone    *AloneUse
	Running  func(ctx context.Context, tx store.SeatTx) (bool, error)
}

type AloneUse struct {
	Label string
	Usage func(ctx context.Context, tx store.SeatTx) (int, error)
}

// CombinedHostsLabel names the shared allowance of hosts with CVE scanning or the macOS agent.
const CombinedHostsLabel = "Hosts with CVE scanning or macOS"

const CVEHostsLabel = "Hosts with CVE scanning"

// CombinedLimit replaces a limit with a shared allowance whenever the licence carries Key.
type CombinedLimit struct {
	Key   string
	Label string
	Usage func(ctx context.Context, tx store.SeatTx, exceptHostID string) (int, error)
}

var coreModules = []ModuleInfo{
	{Key: "core", Label: "Core", Description: "Monitoring, patching, compliance, Docker, remote access, alerts, reports and integrations"},
}

type registry struct {
	mu      sync.RWMutex
	modules []ModuleInfo
	limits  []LimitInfo
	uiFlags map[string]func(Entitlements) string
	fleet   Fleet

	cveService func() string
}

var reg = &registry{}

// CoreModuleKeys returns the module keys core grants without a licence.
func CoreModuleKeys() []string {
	out := make([]string, 0, len(coreModules))
	for _, m := range coreModules {
		out = append(out, m.Key)
	}
	return out
}

func isCoreModule(key string) bool {
	return slices.ContainsFunc(coreModules, func(m ModuleInfo) bool { return m.Key == key })
}

// RegisterModule adds a licensed module key; only ee.Register calls it.
func RegisterModule(key, label, description string) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if isCoreModule(key) || slices.ContainsFunc(reg.modules, func(m ModuleInfo) bool { return m.Key == key }) {
		return
	}
	reg.modules = append(reg.modules, ModuleInfo{Key: key, Label: label, Description: description, EE: true})
}

// FleetHome is the server of the MSP whose fleet this server is in.
type FleetHome struct {
	Host string `json:"host"`
	// Name is what the home calls itself. Nobody has verified it.
	Name *string `json:"name"`
}

// Fleet is what this package asks about the fleet of this server.
type Fleet struct {
	// JoinedOn returns the database cluster on which this server joined the fleet a licence came from, or "" when that is not known. It keeps a copied server from ending the licence of the original.
	JoinedOn func(ctx context.Context, d *database.DB, activationID string) (cluster string, err error)
	// Home returns the home of the fleet this server is in now, or nil.
	Home func(ctx context.Context, d *database.DB) (*FleetHome, error)
}

// RegisterFleet sets these lookups; only ee.Register calls it.
func RegisterFleet(f Fleet) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	reg.fleet = f
}

// RegisterCVEService tells where CVE scanning sends its lookups; only ee.Register calls it.
func RegisterCVEService(url func() string) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	reg.cveService = url
}

func registeredCVEService() func() string {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	return reg.cveService
}

func registeredFleet() Fleet {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	return reg.fleet
}

// RegisterLimit adds a licence limit key; only ee.Register calls it.
func RegisterLimit(l LimitInfo) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if slices.ContainsFunc(reg.limits, func(x LimitInfo) bool { return x.Key == l.Key }) {
		return
	}
	reg.limits = append(reg.limits, l)
}

// RegisterUIFlag adds a server-computed value the frontend reads from entitlements.ui; only ee.Register calls it.
func RegisterUIFlag(name string, fn func(Entitlements) string) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if reg.uiFlags == nil {
		reg.uiFlags = map[string]func(Entitlements) string{}
	}
	reg.uiFlags[name] = fn
}

func uiFlags(e Entitlements) map[string]string {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	out := make(map[string]string, len(reg.uiFlags))
	for name, fn := range reg.uiFlags {
		out[name] = fn(e)
	}
	return out
}

// Catalogue returns every module this build knows, core first.
func Catalogue() []ModuleInfo {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	out := append([]ModuleInfo{}, coreModules...)
	return append(out, reg.modules...)
}

func knownModules() []string {
	cat := Catalogue()
	out := make([]string, 0, len(cat))
	for _, m := range cat {
		out = append(out, m.Key)
	}
	return out
}

func registeredLimits() []LimitInfo {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	return append([]LimitInfo{}, reg.limits...)
}

func knownLimitKeys() []string {
	ls := registeredLimits()
	out := make([]string, 0, len(ls))
	for _, l := range ls {
		out = append(out, l.Key)
	}
	return out
}

func resetRegistryForTest() {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	reg.modules = nil
	reg.limits = nil
	reg.uiFlags = nil
}
