package packages

import (
	"encoding/json"
	"fmt"
	"sort"
)

// Homebrew item kinds, also reported as the package category.
const (
	BrewKindFormula = "formula"
	BrewKindCask    = "cask"
)

// BrewItem is one installed Homebrew formula or cask.
type BrewItem struct {
	Name         string
	ShortName    string
	Kind         string
	Tap          string
	Description  string
	Installed    string
	Available    string
	Outdated     bool
	Pinned       bool
	PkgInstaller bool
}

// BrewInventory is the installed Homebrew state, keyed by full name.
type BrewInventory struct {
	Items map[string]BrewItem
}

type brewInfoJSON struct {
	Formulae []struct {
		Name      string `json:"name"`
		FullName  string `json:"full_name"`
		Tap       string `json:"tap"`
		Desc      string `json:"desc"`
		LinkedKeg string `json:"linked_keg"`
		Installed []struct {
			Version string `json:"version"`
		} `json:"installed"`
		Versions struct {
			Stable string `json:"stable"`
		} `json:"versions"`
		Pinned   bool `json:"pinned"`
		Outdated bool `json:"outdated"`
	} `json:"formulae"`
	Casks []struct {
		Token     string           `json:"token"`
		FullToken string           `json:"full_token"`
		Tap       string           `json:"tap"`
		Desc      string           `json:"desc"`
		Installed *string          `json:"installed"`
		Version   string           `json:"version"`
		Outdated  bool             `json:"outdated"`
		Pinned    bool             `json:"pinned"`
		Artifacts []map[string]any `json:"artifacts"`
	} `json:"casks"`
}

type brewOutdatedEntry struct {
	Name              string   `json:"name"`
	InstalledVersions []string `json:"installed_versions"`
	CurrentVersion    string   `json:"current_version"`
	Pinned            bool     `json:"pinned"`
}

type brewOutdatedJSON struct {
	Formulae []brewOutdatedEntry `json:"formulae"`
	Casks    []brewOutdatedEntry `json:"casks"`
}

// ParseBrewInfo parses `brew info --json=v2 --installed`.
func ParseBrewInfo(data []byte) (BrewInventory, error) {
	var raw brewInfoJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return BrewInventory{}, fmt.Errorf("parse brew info: %w", err)
	}
	inv := BrewInventory{Items: make(map[string]BrewItem, len(raw.Formulae)+len(raw.Casks))}
	for _, f := range raw.Formulae {
		name := firstNonEmpty(f.FullName, f.Name)
		if name == "" || len(f.Installed) == 0 {
			continue
		}
		installed := f.LinkedKeg
		if installed == "" {
			installed = f.Installed[len(f.Installed)-1].Version
		}
		item := BrewItem{
			Name:        name,
			ShortName:   f.Name,
			Kind:        BrewKindFormula,
			Tap:         f.Tap,
			Description: f.Desc,
			Installed:   installed,
			Outdated:    f.Outdated,
			Pinned:      f.Pinned,
		}
		if f.Outdated {
			item.Available = f.Versions.Stable
		}
		inv.Items[name] = item
	}
	for _, c := range raw.Casks {
		name := firstNonEmpty(c.FullToken, c.Token)
		if name == "" || c.Installed == nil {
			continue
		}
		item := BrewItem{
			Name:         name,
			ShortName:    c.Token,
			Kind:         BrewKindCask,
			Tap:          c.Tap,
			Description:  c.Desc,
			Installed:    *c.Installed,
			Outdated:     c.Outdated,
			Pinned:       c.Pinned,
			PkgInstaller: caskUsesInstaller(c.Artifacts),
		}
		if c.Outdated {
			item.Available = c.Version
		}
		inv.Items[name] = item
	}
	return inv, nil
}

// pkg and installer artifacts run a macOS installer package or script that
// asks for an administrator, which the prefix owner cannot provide.
func caskUsesInstaller(artifacts []map[string]any) bool {
	for _, a := range artifacts {
		if _, ok := a["pkg"]; ok {
			return true
		}
		if _, ok := a["installer"]; ok {
			return true
		}
	}
	return false
}

// ApplyBrewOutdated overlays `brew outdated --json=v2`, which is authoritative
// for what `brew upgrade` will act on.
func (inv *BrewInventory) ApplyBrewOutdated(data []byte) error {
	var raw brewOutdatedJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("parse brew outdated: %w", err)
	}
	outdated := map[string]brewOutdatedEntry{}
	for _, e := range raw.Formulae {
		outdated[BrewKindFormula+":"+e.Name] = e
	}
	for _, e := range raw.Casks {
		outdated[BrewKindCask+":"+e.Name] = e
	}
	for name, item := range inv.Items {
		e, ok := outdated[item.Kind+":"+item.Name]
		if !ok {
			e, ok = outdated[item.Kind+":"+item.ShortName]
		}
		item.Outdated = ok
		item.Available = ""
		if ok {
			item.Available = e.CurrentVersion
			item.Pinned = item.Pinned || e.Pinned
		}
		inv.Items[name] = item
	}
	return nil
}

// Lookup finds an item by full or short name.
func (inv BrewInventory) Lookup(name string) (BrewItem, bool) {
	if item, ok := inv.Items[name]; ok {
		return item, true
	}
	for _, item := range inv.Items {
		if item.ShortName == name {
			return item, true
		}
	}
	return BrewItem{}, false
}

// Sorted returns the items ordered by kind then name.
func (inv BrewInventory) Sorted() []BrewItem {
	out := make([]BrewItem, 0, len(inv.Items))
	for _, item := range inv.Items {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind > out[j].Kind
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
