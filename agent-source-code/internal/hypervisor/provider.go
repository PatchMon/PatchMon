// Package hypervisor describes the hypervisor a host runs and the guests on it.
package hypervisor

import (
	"context"
	"errors"
)

// Provider is one hypervisor's driver. It runs where root is: in the helper on Linux.
type Provider interface {
	// Describe returns the platform, version, cluster and capabilities of this node.
	Describe(ctx context.Context) (Description, error)
	// List returns the guests this node holds now, without templates.
	List(ctx context.Context, withStorage bool) ([]Guest, error)
}

// Guest kinds.
const (
	KindVM        = "vm"
	KindContainer = "container"
)

// Guest states.
const (
	StateRunning = "running"
	StateStopped = "stopped"
	StatePaused  = "paused"
	StateUnknown = "unknown"
)

// Limits the server puts on one inventory.
const (
	MaxGuests         = 2000
	MaxInventoryBytes = 1 << 20
)

// DefaultMaxUsedPercent is the storage limit reported when policy.yaml does not set one.
const DefaultMaxUsedPercent = 85

// ErrNone is returned on a host that runs no supported hypervisor.
var ErrNone = errors.New("this host runs no supported hypervisor")

// ErrUnsupported marks an operation the driver does not offer.
var ErrUnsupported = errors.New("not supported by this hypervisor driver")

// Capabilities is what the driver can do on this node.
type Capabilities struct {
	List     bool `json:"list"`
	Identify bool `json:"identify"`
	Snapshot bool `json:"snapshot"`
	Delete   bool `json:"delete"`
}

// Description identifies the hypervisor and this node.
type Description struct {
	Platform     string       `json:"platform"`
	PlatformName string       `json:"platform_name"`
	Version      string       `json:"version"`
	IDLabel      string       `json:"id_label"`
	ClusterKey   string       `json:"cluster_key"`
	ClusterName  *string      `json:"cluster_name"`
	NodeName     string       `json:"node_name"`
	Clustered    bool         `json:"clustered"`
	Capabilities Capabilities `json:"capabilities"`
}

// Guest is one VM or container.
type Guest struct {
	ExternalID   string           `json:"external_id"`
	Kind         string           `json:"kind"`
	Name         string           `json:"name"`
	State        string           `json:"state"`
	HardwareUUID *string          `json:"hardware_uuid"`
	PlatformUID  *string          `json:"platform_uid"`
	MACs         []string         `json:"macs"`
	Snapshot     *SnapshotSupport `json:"snapshot"`
}

// SnapshotSupport says whether a guest's disks can be snapshotted.
type SnapshotSupport struct {
	Supported       bool      `json:"supported"`
	Reason          *string   `json:"reason"`
	UncoveredMounts int       `json:"uncovered_mounts"`
	Storage         []Storage `json:"storage"`
}

// Storage is the use of one storage that holds a guest's disks.
type Storage struct {
	Name            string `json:"name"`
	Type            string `json:"type"`
	UsedPercent     int    `json:"used_percent"`
	MetadataPercent *int   `json:"metadata_percent"`
}

// SnapshotPolicy is what the node's policy.yaml says about snapshots.
type SnapshotPolicy struct {
	Allowed        bool `json:"allowed"`
	MaxUsedPercent int  `json:"max_used_percent"`
}

// Inventory is one node's report.
type Inventory struct {
	Description
	InventoryAllowed bool           `json:"inventory_allowed"`
	Snapshots        SnapshotPolicy `json:"snapshots"`
	Guests           []Guest        `json:"guests"`
}

// Collect describes the node and, when allowed, lists its guests.
func Collect(ctx context.Context, p Provider, allowed bool) (*Inventory, error) {
	d, err := p.Describe(ctx)
	if err != nil {
		return nil, err
	}
	inv := &Inventory{
		Description:      d,
		InventoryAllowed: allowed,
		Snapshots:        SnapshotPolicy{MaxUsedPercent: DefaultMaxUsedPercent},
		Guests:           []Guest{},
	}
	if !allowed {
		return inv, nil
	}
	guests, err := p.List(ctx, false)
	if err != nil {
		return nil, err
	}
	if guests != nil {
		inv.Guests = guests
	}
	return inv, nil
}
