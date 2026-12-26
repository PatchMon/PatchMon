// Package hypervisor holds the rules for guest lists and for links between hosts and guests.
// It never names a platform: behaviour comes from the capabilities a node reports.
package hypervisor

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
)

const (
	MaxInventoryBytes = 1 << 20
	MaxGuests         = 2000

	// StaleAfter is how old a node's guest list may be before it is no longer relied on.
	StaleAfter = time.Hour
	// KeepGoneFor is how long a guest its node no longer reports is kept.
	KeepGoneFor = 7 * 24 * time.Hour
	// KeepSilentNodeFor is how long the guests of a node that sends no list are kept.
	KeepSilentNodeFor = 7 * 24 * time.Hour
	// MinInventoryGap is the shortest time between two lists of one node.
	MinInventoryGap = 10 * time.Second
	// MaxShared is how many guests, or hosts, can have a hardware UUID or MAC address in common. One that more share says
	// nothing about which is which, so it is not compared.
	MaxShared = 32
	// MaxContextGuests and MaxContextMACs limit what all nodes of one context keep together.
	MaxContextGuests = 20000
	MaxContextMACs   = 100000
	// MaxNodeMACs keeps a few nodes from using up MaxContextMACs.
	MaxNodeMACs = 10000
	// MaxMACs is how many MAC addresses one guest can have.
	MaxMACs = 32

	maxText       = 100
	maxKey        = 128
	maxGuestName  = 255
	maxStorage    = 256
	maxReasonCode = 64
)

// Guest kinds.
const (
	KindVM        = "vm"
	KindContainer = "container"
)

// Error codes for guest lists: one breaks the message limits, or all nodes together have too many guests.
const (
	CodeInvalidInventory = "invalid_inventory"
	CodeTooManyGuests    = "too_many_guests"
)

var (
	platformPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)
	keyPattern      = regexp.MustCompile(`^[A-Za-z0-9:._{}-]+$`)
	uuidPattern     = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	macPattern      = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)
	reasonPattern   = regexp.MustCompile(`^[a-z][a-z_]*$`)
)

// Inventory is the guest list a node reports.
type Inventory struct {
	Platform         string           `json:"platform"`
	PlatformName     string           `json:"platform_name"`
	Version          string           `json:"version"`
	IDLabel          string           `json:"id_label"`
	ClusterKey       string           `json:"cluster_key"`
	ClusterName      *string          `json:"cluster_name"`
	NodeName         string           `json:"node_name"`
	Clustered        bool             `json:"clustered"`
	InventoryAllowed bool             `json:"inventory_allowed"`
	Capabilities     Capabilities     `json:"capabilities"`
	Snapshots        SnapshotSettings `json:"snapshots"`
	Guests           []ReportedGuest  `json:"guests"`
}

// Capabilities is what a node's agent can do for its guests.
type Capabilities struct {
	List     bool `json:"list"`
	Identify bool `json:"identify"`
	Snapshot bool `json:"snapshot"`
	Delete   bool `json:"delete"`
}

// SnapshotSettings is what root on the node allows.
type SnapshotSettings struct {
	Allowed        bool   `json:"allowed"`
	MaxUsedPercent *int32 `json:"max_used_percent"`
}

// ReportedGuest is one guest in an inventory.
type ReportedGuest struct {
	ExternalID   string         `json:"external_id"`
	Kind         string         `json:"kind"`
	Name         string         `json:"name"`
	State        string         `json:"state"`
	HardwareUUID *string        `json:"hardware_uuid"`
	PlatformUID  *string        `json:"platform_uid"`
	MACs         []string       `json:"macs"`
	Snapshot     *GuestSnapshot `json:"snapshot"`
}

// GuestSnapshot says whether a guest's disks can be snapshotted.
type GuestSnapshot struct {
	Supported       bool      `json:"supported"`
	Reason          *string   `json:"reason"`
	UncoveredMounts int       `json:"uncovered_mounts"`
	Storage         []Storage `json:"storage"`
}

// Storage is the fill level of one storage a guest uses.
type Storage struct {
	Name            string   `json:"name"`
	Type            string   `json:"type"`
	UsedPercent     *float64 `json:"used_percent"`
	MetadataPercent *float64 `json:"metadata_percent"`
}

// ErrNotAHypervisor is returned for the message an agent sends when its host stopped being a hypervisor.
var ErrNotAHypervisor = errors.New("the host is no longer a hypervisor")

// InventoryMessage is what a node sends: its guest list, or only that its host stopped being a hypervisor.
type InventoryMessage struct {
	Inventory
	Hypervisor *bool `json:"hypervisor"`
}

// InventoryShape is the most entries a message may have in each of its lists, for all guests together.
var InventoryShape = jsonlimit.For[InventoryMessage](map[string]int{
	"guests": MaxGuests, "guests.macs": MaxGuests * MaxMACs, "guests.snapshot.storage": 8 * MaxGuests,
})

// Accept checks a decoded message and returns its guest list.
func (m *InventoryMessage) Accept() (*Inventory, error) {
	if m.Hypervisor != nil {
		if !*m.Hypervisor && len(m.Guests) == 0 && m.Platform == "" {
			return nil, ErrNotAHypervisor
		}
		return nil, errors.New("hypervisor is only sent as false and alone")
	}
	if err := m.normalise(); err != nil {
		return nil, err
	}
	return &m.Inventory, nil
}

func (inv *Inventory) normalise() error {
	if !platformPattern.MatchString(inv.Platform) {
		return errors.New("platform is not valid")
	}
	if !validKey(inv.ClusterKey) {
		return errors.New("cluster_key is not valid")
	}
	for _, name := range []*string{&inv.PlatformName, &inv.Version, &inv.IDLabel, &inv.NodeName, inv.ClusterName} {
		if name != nil {
			*name = withoutFormatting(*name)
		}
	}
	if inv.ClusterName != nil && *inv.ClusterName == "" {
		inv.ClusterName = nil
	}
	for name, v := range map[string]string{"platform_name": inv.PlatformName, "version": inv.Version, "id_label": inv.IDLabel, "node_name": inv.NodeName} {
		if v == "" || !validText(v) {
			return fmt.Errorf("%s is not valid", name)
		}
	}
	if inv.ClusterName != nil && !validText(*inv.ClusterName) {
		return errors.New("cluster_name is not valid")
	}
	if p := inv.Snapshots.MaxUsedPercent; p != nil && (*p < 1 || *p > 100) {
		return errors.New("max_used_percent is not valid")
	}
	if !inv.InventoryAllowed && len(inv.Guests) > 0 {
		return errors.New("guests sent while the guest list is not allowed")
	}
	seen := make(map[string]struct{}, len(inv.Guests))
	for i := range inv.Guests {
		g := &inv.Guests[i]
		if err := g.normalise(inv.Snapshots.Allowed); err != nil {
			return fmt.Errorf("guest %d: %w", i, err)
		}
		if _, dup := seen[g.ExternalID]; dup {
			return fmt.Errorf("guest %d: external_id is listed twice", i)
		}
		seen[g.ExternalID] = struct{}{}
	}
	return nil
}

func (g *ReportedGuest) normalise(snapshotsAllowed bool) error {
	if !validKey(g.ExternalID) {
		return errors.New("external_id is not valid")
	}
	if g.Kind != KindVM && g.Kind != KindContainer {
		return errors.New("kind is not valid")
	}
	switch g.State {
	case "running", "stopped", "paused", "unknown":
	default:
		return errors.New("state is not valid")
	}
	g.Name = cleanName(g.Name)
	if g.HardwareUUID != nil && (g.Kind == KindContainer || !uuidPattern.MatchString(*g.HardwareUUID)) {
		return errors.New("hardware_uuid is not valid")
	}
	if g.PlatformUID != nil && !validKey(*g.PlatformUID) {
		return errors.New("platform_uid is not valid")
	}
	if len(g.MACs) > MaxMACs {
		return errors.New("too many macs")
	}
	slices.Sort(g.MACs)
	g.MACs = slices.Compact(g.MACs)
	for _, m := range g.MACs {
		if !macPattern.MatchString(m) {
			return errors.New("mac is not valid")
		}
	}
	if !snapshotsAllowed {
		g.Snapshot = nil
	}
	if g.Snapshot != nil {
		return g.Snapshot.check()
	}
	return nil
}

func (s *GuestSnapshot) check() error {
	if s.Reason != nil && (len(*s.Reason) > maxReasonCode || !reasonPattern.MatchString(*s.Reason)) {
		return errors.New("snapshot reason is not valid")
	}
	if s.UncoveredMounts < 0 || len(s.Storage) > maxStorage {
		return errors.New("snapshot is not valid")
	}
	for _, st := range s.Storage {
		if !validText(st.Name) || !validText(st.Type) || !validPercent(st.UsedPercent) || !validPercent(st.MetadataPercent) {
			return errors.New("snapshot storage is not valid")
		}
	}
	return nil
}

func validPercent(p *float64) bool { return p == nil || (*p >= 0 && *p <= 100) }

func validKey(s string) bool { return len(s) <= maxKey && keyPattern.MatchString(s) }

func validText(s string) bool {
	return utf8.RuneCountInString(s) <= maxText && !strings.ContainsFunc(s, unicode.IsControl)
}

// withoutFormatting removes invisible characters, such as those that turn the direction of the text around them.
func withoutFormatting(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

func cleanName(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, withoutFormatting(s)))
	if r := []rune(s); len(r) > maxGuestName {
		s = string(r[:maxGuestName])
	}
	return s
}
