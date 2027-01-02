package macos

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Paths of the Spotlight tools used for the App Store inventory.
const (
	MdfindPath = "/usr/bin/mdfind"
	MdlsPath   = "/usr/bin/mdls"
)

const (
	appStoreLookupTTL   = 24 * time.Hour
	appStoreLookupChunk = 50
	maxAppStoreApps     = 500
	commercePrefs       = "/Library/Preferences/com.apple.commerce.plist"
)

// AppStoreApp is an installed Mac App Store app.
type AppStoreApp struct {
	Name     string
	Path     string
	BundleID string
	Version  string
	AdamID   string
}

// ParseMdls reads `mdls -name ...` output into attribute values; (null) is empty.
func ParseMdls(out string) map[string]string {
	vals := map[string]string{}
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		key, val, ok := strings.Cut(scanner.Text(), "=")
		if !ok {
			continue
		}
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		if val == "(null)" {
			val = ""
		}
		if uq, err := strconv.Unquote(val); err == nil {
			val = uq
		}
		vals[key] = val
	}
	return vals
}

// Repository names that macOS packages attribute their source to.
const (
	AppStoreRepoName       = "Mac App Store"
	SoftwareUpdateRepoName = "Apple Software Update"
)

// HasAppStoreApps reports whether any App Store app is installed, without
// reading each app's metadata.
func HasAppStoreApps() bool {
	if out, err := runOutput(quickTimeout, MdfindPath, "kMDItemAppStoreHasReceipt == 1"); err == nil && len(appPathsFromMdfind(string(out))) > 0 {
		return true
	}
	return len(receiptScan("/Applications")) > 0
}

// ListAppStoreApps finds App Store apps through Spotlight, falling back to a
// receipt scan of /Applications when Spotlight is off or returns nothing.
func ListAppStoreApps() ([]AppStoreApp, error) {
	var paths []string
	if out, err := runOutput(quickTimeout, MdfindPath, "kMDItemAppStoreHasReceipt == 1"); err == nil {
		paths = appPathsFromMdfind(string(out))
	}
	if len(paths) == 0 {
		paths = receiptScan("/Applications")
	}
	if len(paths) > maxAppStoreApps {
		paths = paths[:maxAppStoreApps]
	}
	apps := make([]AppStoreApp, 0, len(paths))
	for _, p := range paths {
		apps = append(apps, describeApp(p))
	}
	return apps, nil
}

func appPathsFromMdfind(out string) []string {
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if filepath.IsAbs(line) && strings.HasSuffix(line, ".app") {
			paths = append(paths, line)
		}
	}
	sort.Strings(paths)
	return paths
}

func receiptScan(dir string) []string {
	receipts, _ := filepath.Glob(filepath.Join(dir, "*.app", "Contents", "_MASReceipt"))
	paths := make([]string, 0, len(receipts))
	for _, r := range receipts {
		paths = append(paths, filepath.Dir(filepath.Dir(r)))
	}
	sort.Strings(paths)
	return paths
}

func describeApp(path string) AppStoreApp {
	app := AppStoreApp{Path: path, Name: strings.TrimSuffix(filepath.Base(path), ".app")}
	if out, err := runOutput(quickTimeout, MdlsPath, "-name", "kMDItemCFBundleIdentifier", "-name", "kMDItemVersion",
		"-name", "kMDItemAppStoreAdamID", "-name", "kMDItemDisplayName", "--", path); err == nil {
		v := ParseMdls(string(out))
		app.BundleID = v["kMDItemCFBundleIdentifier"]
		app.Version = v["kMDItemVersion"]
		app.AdamID = v["kMDItemAppStoreAdamID"]
		if n := v["kMDItemDisplayName"]; n != "" {
			app.Name = strings.TrimSuffix(n, ".app")
		}
	}
	if app.Version == "" || app.BundleID == "" {
		if info, err := readAppInfo(path); err == nil {
			if m, ok := info.(map[string]any); ok {
				if app.Version == "" {
					app.Version, _ = m["CFBundleShortVersionString"].(string)
				}
				if app.BundleID == "" {
					app.BundleID, _ = m["CFBundleIdentifier"].(string)
				}
			}
		}
	}
	if _, err := strconv.ParseUint(app.AdamID, 10, 64); err != nil {
		app.AdamID = ""
	}
	return app
}

func readAppInfo(path string) (any, error) {
	data, err := readAppInfoPlist(path)
	if err != nil {
		return nil, err
	}
	xmlData, err := convertPlistToXML(data)
	if err != nil {
		return nil, err
	}
	return ParsePlistXML(xmlData)
}

// AppStoreAutoUpdate reads the system App Store automatic update setting.
func AppStoreAutoUpdate() (enabled, known bool) {
	v, err := ReadPlist(commercePrefs)
	if err != nil {
		return false, false
	}
	m, ok := v.(map[string]any)
	if !ok {
		return false, false
	}
	enabled, known = m["AutoUpdate"].(bool)
	return enabled, known
}

// AppStoreLookupResult is one result from the iTunes Lookup API.
type AppStoreLookupResult struct {
	TrackID          int64  `json:"trackId"`
	TrackName        string `json:"trackName"`
	BundleID         string `json:"bundleId"`
	Version          string `json:"version"`
	Kind             string `json:"kind"`
	MinimumOSVersion string `json:"minimumOsVersion"`
}

// ParseAppStoreLookup parses an iTunes Lookup API response.
func ParseAppStoreLookup(data []byte) ([]AppStoreLookupResult, error) {
	var resp struct {
		Results []AppStoreLookupResult `json:"results"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("parse App Store lookup: %w", err)
	}
	return resp.Results, nil
}

var countryCodeRe = regexp.MustCompile(`^[a-z]{2}$`)

// ParseAppleLocale returns the storefront country for an AppleLocale such as
// en_GB or en_US@rg=gbzzzz, preferring the region override.
func ParseAppleLocale(locale string) string {
	if _, rg, ok := strings.Cut(locale, "@rg="); ok && len(rg) >= 2 {
		if cc := strings.ToLower(rg[:2]); countryCodeRe.MatchString(cc) {
			return cc
		}
	}
	base, _, _ := strings.Cut(locale, "@")
	if _, region, ok := strings.Cut(base, "_"); ok && len(region) >= 2 {
		if cc := strings.ToLower(region[:2]); countryCodeRe.MatchString(cc) {
			return cc
		}
	}
	return ""
}

// StorefrontCountries returns the console user's storefront, then gb and us.
func StorefrontCountries() []string {
	var countries []string
	if cu, err := CurrentConsoleUser(); err == nil {
		if v, err := ReadPlist(filepath.Join(cu.Home, "Library", "Preferences", ".GlobalPreferences.plist")); err == nil {
			if m, ok := v.(map[string]any); ok {
				locale, _ := m["AppleLocale"].(string)
				if cc := ParseAppleLocale(locale); cc != "" {
					countries = append(countries, cc)
				}
			}
		}
	}
	for _, cc := range []string{"gb", "us"} {
		if len(countries) == 0 || !containsString(countries, cc) {
			countries = append(countries, cc)
		}
	}
	return countries
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

type appStoreLookupCache struct {
	FetchedAt time.Time                       `json:"fetched_at"`
	Country   string                          `json:"country"`
	Results   map[string]AppStoreLookupResult `json:"results"`
	Missing   []string                        `json:"missing"`
}

// AppStoreLookupFetcher queries the lookup API for ids in one storefront.
type AppStoreLookupFetcher func(ids []string, country string) ([]AppStoreLookupResult, error)

// LookupAppStoreVersions returns the store's current release per adamId, from
// a 24 h on-disk cache when it covers every id, otherwise from the API.
func LookupAppStoreVersions(ids, countries []string, cachePath string, now time.Time, fetch AppStoreLookupFetcher) (map[string]AppStoreLookupResult, error) {
	if len(ids) == 0 || len(countries) == 0 {
		return map[string]AppStoreLookupResult{}, nil
	}
	if c, ok := readLookupCache(cachePath); ok && c.Country == countries[0] && now.Sub(c.FetchedAt) < appStoreLookupTTL && c.covers(ids) {
		return c.Results, nil
	}

	results := map[string]AppStoreLookupResult{}
	pending := append([]string(nil), ids...)
	var firstErr error
	for _, cc := range countries {
		if len(pending) == 0 {
			break
		}
		for start := 0; start < len(pending); start += appStoreLookupChunk {
			chunk := pending[start:min(start+appStoreLookupChunk, len(pending))]
			got, err := fetch(chunk, cc)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			for _, r := range got {
				results[strconv.FormatInt(r.TrackID, 10)] = r
			}
		}
		var still []string
		for _, id := range pending {
			if _, ok := results[id]; !ok {
				still = append(still, id)
			}
		}
		pending = still
	}
	if firstErr != nil && len(results) == 0 {
		return nil, firstErr
	}
	writeLookupCache(cachePath, appStoreLookupCache{FetchedAt: now, Country: countries[0], Results: results, Missing: pending})
	return results, nil
}

func (c appStoreLookupCache) covers(ids []string) bool {
	for _, id := range ids {
		if _, ok := c.Results[id]; !ok && !containsString(c.Missing, id) {
			return false
		}
	}
	return true
}

func readLookupCache(path string) (appStoreLookupCache, bool) {
	data, err := readCapped(path, 4<<20)
	if err != nil {
		return appStoreLookupCache{}, false
	}
	var c appStoreLookupCache
	if json.Unmarshal(data, &c) != nil || c.Results == nil {
		return appStoreLookupCache{}, false
	}
	return c, true
}

func writeLookupCache(path string, c appStoreLookupCache) {
	data, err := json.Marshal(c)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".appstore-*.json")
	if err != nil {
		return
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return
	}
	if tmp.Close() == nil {
		_ = os.Rename(tmp.Name(), path)
	}
}

// FetchAppStoreLookup queries https://itunes.apple.com/lookup.
func FetchAppStoreLookup(ids []string, country string) ([]AppStoreLookupResult, error) {
	q := url.Values{"id": {strings.Join(ids, ",")}, "country": {country}}
	hc := &http.Client{Timeout: 20 * time.Second}
	resp, err := hc.Get("https://itunes.apple.com/lookup?" + q.Encode())
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("itunes lookup returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	return ParseAppStoreLookup(data)
}

// AppStoreUpdate is the outcome of comparing an installed app with the store.
type AppStoreUpdate struct {
	Available   string
	NeedsUpdate bool
	Note        string
}

// EvaluateAppStoreApp decides whether an app is outdated. A result is trusted
// when its bundle id matches the installed app; minimumOsVersion is checked only
// for mac-software, since a universal "software" listing carries the iOS minimum.
func EvaluateAppStoreApp(app AppStoreApp, r *AppStoreLookupResult, hostOS string) AppStoreUpdate {
	if r == nil || r.Version == "" {
		return AppStoreUpdate{}
	}
	versionsOK := looseVersionComparable(r.Version) && looseVersionComparable(app.Version)
	if versionsOK && CompareLooseVersions(r.Version, app.Version) <= 0 {
		return AppStoreUpdate{}
	}
	u := AppStoreUpdate{Available: r.Version}
	switch {
	case !versionsOK || r.BundleID == "" || r.BundleID != app.BundleID:
		u.Note = "App Store version check is low confidence for this app"
	case r.Kind == "mac-software" && r.MinimumOSVersion != "" && hostOS != "" && CompareLooseVersions(hostOS, r.MinimumOSVersion) < 0:
		u.Note = "App Store update requires macOS " + r.MinimumOSVersion
	default:
		u.NeedsUpdate = true
	}
	return u
}

func looseVersionComparable(v string) bool {
	tokens := strings.FieldsFunc(v, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(tokens) == 0 {
		return false
	}
	_, err := strconv.ParseUint(tokens[0], 10, 64)
	return err == nil
}

// CompareLooseVersions compares dotted versions segment by segment, numerically
// where both segments are numbers. It returns -1, 0 or 1.
func CompareLooseVersions(a, b string) int {
	split := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	}
	as, bs := split(a), split(b)
	for i := 0; i < max(len(as), len(bs)); i++ {
		x, y := "0", "0"
		if i < len(as) {
			x = as[i]
		}
		if i < len(bs) {
			y = bs[i]
		}
		xn, xerr := strconv.ParseUint(x, 10, 64)
		yn, yerr := strconv.ParseUint(y, 10, 64)
		switch {
		case xerr == nil && yerr == nil:
			if xn != yn {
				if xn < yn {
					return -1
				}
				return 1
			}
		case x != y:
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
