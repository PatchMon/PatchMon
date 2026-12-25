package macpackages

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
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

	Homepage           string
	Deprecated         bool
	Disabled           bool
	DeprecationReason  string
	AutoUpdates        bool
	InstalledOnRequest *bool
}

type brewLifecycle struct {
	Homepage          string `json:"homepage"`
	Deprecated        bool   `json:"deprecated"`
	Disabled          bool   `json:"disabled"`
	DeprecationReason any    `json:"deprecation_reason"`
	DeprecationDate   any    `json:"deprecation_date"`
	DisableReason     any    `json:"disable_reason"`
	DisableDate       any    `json:"disable_date"`
}

func (l brewLifecycle) apply(item *BrewItem) {
	item.Homepage = safeHomepage(l.Homepage)
	item.Deprecated, item.Disabled = l.Deprecated, l.Disabled
	switch {
	case l.Disabled:
		item.DeprecationReason = lifecycleReason(l.DisableReason, l.DisableDate)
	case l.Deprecated:
		item.DeprecationReason = lifecycleReason(l.DeprecationReason, l.DeprecationDate)
	}
}

const maxLifecycleReason = 200

// lifecycleReason turns brew's reason, often a symbol like repo_archived, and
// its date into a short phrase.
func lifecycleReason(reason, date any) string {
	r, _ := reason.(string)
	d, _ := date.(string)
	r = strings.ReplaceAll(cleanMeta(r), "_", " ")
	d = cleanMeta(d)
	switch {
	case r != "" && d != "":
		r += ", since " + d
	case d != "":
		r = "since " + d
	}
	return truncateRunes(r, maxLifecycleReason)
}

func safeHomepage(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 || strings.ContainsFunc(raw, unicode.IsControl) {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	return raw
}

func cleanMeta(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// BrewInventory is the installed Homebrew state, keyed by kind and full name,
// because a formula and a cask may share a name.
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
			Version            string `json:"version"`
			InstalledOnRequest *bool  `json:"installed_on_request"`
		} `json:"installed"`
		Versions struct {
			Stable string `json:"stable"`
		} `json:"versions"`
		Pinned   bool `json:"pinned"`
		Outdated bool `json:"outdated"`
		brewLifecycle
	} `json:"formulae"`
	Casks []struct {
		Token       string           `json:"token"`
		FullToken   string           `json:"full_token"`
		Tap         string           `json:"tap"`
		Desc        string           `json:"desc"`
		Installed   *string          `json:"installed"`
		Version     string           `json:"version"`
		Outdated    bool             `json:"outdated"`
		Pinned      bool             `json:"pinned"`
		AutoUpdates bool             `json:"auto_updates"`
		Artifacts   []map[string]any `json:"artifacts"`
		brewLifecycle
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
		f.apply(&item)
		item.InstalledOnRequest = f.Installed[0].InstalledOnRequest
		for _, k := range f.Installed {
			if k.Version == installed && k.InstalledOnRequest != nil {
				item.InstalledOnRequest = k.InstalledOnRequest
			}
		}
		inv.Items[brewKey(BrewKindFormula, name)] = item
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
		c.apply(&item)
		onRequest := true
		item.InstalledOnRequest = &onRequest
		item.AutoUpdates = c.AutoUpdates
		if item.AutoUpdates {
			item.Outdated = false
		}
		inv.Items[brewKey(BrewKindCask, name)] = item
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
		item.Outdated = ok && !item.AutoUpdates
		item.Available = ""
		if ok {
			item.Available = e.CurrentVersion
			item.Pinned = item.Pinned || e.Pinned
		}
		inv.Items[name] = item
	}
	return nil
}

func brewKey(kind, name string) string { return kind + ":" + name }

// Lookup finds an item by full or short name, preferring a formula over a cask.
func (inv BrewInventory) Lookup(name string) (BrewItem, bool) {
	if item, ok := inv.LookupKind(BrewKindFormula, name); ok {
		return item, true
	}
	return inv.LookupKind(BrewKindCask, name)
}

// LookupKind finds a formula or cask by full or short name.
func (inv BrewInventory) LookupKind(kind, name string) (BrewItem, bool) {
	if item, ok := inv.Items[brewKey(kind, name)]; ok {
		return item, true
	}
	for _, item := range inv.Items {
		if item.Kind == kind && item.ShortName == name {
			return item, true
		}
	}
	return BrewItem{}, false
}

// caskSuffix marks a cask whose name is also an installed formula, because the
// server keys packages by name alone.
const caskSuffix = " (cask)"

// ReportName is the package name sent to the server.
func (inv BrewInventory) ReportName(item BrewItem) string {
	if item.Kind == BrewKindCask {
		if _, clash := inv.Items[brewKey(BrewKindFormula, item.Name)]; clash {
			return item.Name + caskSuffix
		}
	}
	return item.Name
}

// Resolve maps a reported package name back to its item.
func (inv BrewInventory) Resolve(name string) (BrewItem, bool) {
	if token, ok := strings.CutSuffix(name, caskSuffix); ok {
		return inv.LookupKind(BrewKindCask, token)
	}
	return inv.Lookup(name)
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
