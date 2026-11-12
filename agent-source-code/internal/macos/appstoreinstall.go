package macos

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os/user"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const appleRootCAFingerprint = "B0B1730ECBC7FF4505142C49F1295E6EDA6BCAED7E2C68C5BE91B5A11001F024"

const (
	maxAppStorePkgBytes     int64 = 64 << 30
	maxAppStoreReceiptBytes int64 = 1 << 20
	maxPkgMetadataBytes     int64 = 1 << 20
	maxPayloadEntries             = 2_000_000
)

const (
	appStorePkgStatus     = "signed by Apple for the App Store"
	appStoreInstallerLeaf = "Apple Mac OS Installer Package Signing"
	applicationsPath      = "/Applications"
)

// MasStepAsUserCommand is the hidden agent subcommand that runs one App Store
// install step as the console user.
const MasStepAsUserCommand = "mas-step-as-user"

const (
	masStepCollect  = "collect"
	masStepAsk      = "ask"
	masStepQuit     = "quit"
	masStepRegister = "register"
	masStepOpen     = "open"
)

const (
	askQuit    = "quit"
	askLater   = "later"
	askTimeout = "timeout"
)

// AppStoreInstallError is why the agent did not install a downloaded App Store
// package. Failed marks errors that leave the Mac in a state needing attention.
type AppStoreInstallError struct {
	Reason string
	Failed bool
}

func (e *AppStoreInstallError) Error() string { return e.Reason }

func verifyFailed(format string, args ...any) error {
	return &AppStoreInstallError{Reason: "App Store package failed verification: " + fmt.Sprintf(format, args...)}
}

var (
	bundleIDRe       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,254}$`)
	pkgVersionRe     = regexp.MustCompile(`^[0-9][0-9A-Za-z.+_-]{0,63}$`)
	componentPkgRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,250}\.pkg$`)
	pkgutilCertRe    = regexp.MustCompile(`^\s*(\d+)\.\s+(\S.*?)\s*$`)
	pkgutilHexLineRe = regexp.MustCompile(`^\s*([0-9A-F]{2}(?: [0-9A-F]{2})*)\s*$`)
)

func validBundleID(id string) bool {
	return bundleIDRe.MatchString(id) && !strings.Contains(id, "..")
}

func validAppName(name string) bool {
	if name == "" || len(name) > 200 || !utf8.ValidString(name) || name == "." || name == ".." {
		return false
	}
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "-") || strings.ContainsAny(name, "/:") || strings.TrimSpace(name) != name {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func appStoreTargetName(p string) (string, bool) {
	return appTargetName(applicationsPath, p)
}

func appTargetName(dir, p string) (string, bool) {
	if path.Clean(p) != p || path.Dir(p) != dir {
		return "", false
	}
	name, ok := strings.CutSuffix(path.Base(p), ".app")
	return name, ok && validAppName(name)
}

func validPkgVersion(v string) bool {
	return pkgVersionRe.MatchString(v)
}

func appStoreAppRequirement(bundleID string) (string, error) {
	if !validBundleID(bundleID) {
		return "", fmt.Errorf("invalid bundle identifier %q", bundleID)
	}
	return `anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.9] exists and identifier "` + bundleID + `"`, nil
}

type pkgCertificate struct {
	Name   string
	SHA256 string
}

type pkgSignatureChain struct {
	Statuses         []string
	TrustedTimestamp bool
	Certificates     []pkgCertificate
}

func parsePkgutilChain(out string) pkgSignatureChain {
	var sig pkgSignatureChain
	inFingerprint := false
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "Status: "):
			sig.Statuses = append(sig.Statuses, strings.TrimPrefix(trimmed, "Status: "))
			inFingerprint = false
		case strings.HasPrefix(trimmed, "Signed with a trusted timestamp on: "):
			sig.TrustedTimestamp = true
		case trimmed == "SHA256 Fingerprint:":
			inFingerprint = len(sig.Certificates) > 0
		case inFingerprint && pkgutilHexLineRe.MatchString(line):
			c := &sig.Certificates[len(sig.Certificates)-1]
			c.SHA256 += strings.ReplaceAll(trimmed, " ", "")
		default:
			inFingerprint = false
			if m := pkgutilCertRe.FindStringSubmatch(line); m != nil && m[1] == strconv.Itoa(len(sig.Certificates)+1) {
				sig.Certificates = append(sig.Certificates, pkgCertificate{Name: m[2]})
			}
		}
	}
	return sig
}

func checkAppStorePkgSignature(sig pkgSignatureChain) error {
	switch {
	case len(sig.Statuses) != 1 || sig.Statuses[0] != appStorePkgStatus:
		return verifyFailed("pkgutil does not report %q", appStorePkgStatus)
	case !sig.TrustedTimestamp:
		return verifyFailed("the signature has no trusted timestamp")
	case len(sig.Certificates) < 2:
		return verifyFailed("the certificate chain is incomplete")
	case sig.Certificates[0].Name != appStoreInstallerLeaf:
		return verifyFailed("the package is signed by %q, not %q", sig.Certificates[0].Name, appStoreInstallerLeaf)
	case sig.Certificates[len(sig.Certificates)-1].SHA256 != appleRootCAFingerprint:
		return verifyFailed("the certificate chain does not end at Apple Root CA")
	}
	return nil
}

func checkAppStoreSpctl(out string) error {
	accepted, source := false, false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasSuffix(line, ": accepted"):
			accepted = true
		case line == "source=Mac App Store":
			source = true
		}
	}
	if !accepted {
		return verifyFailed("Gatekeeper did not accept the package")
	}
	if !source {
		return verifyFailed("Gatekeeper does not report the Mac App Store as the source")
	}
	return nil
}

type appStoreDistribution struct {
	BundleID     string
	Version      string
	AppName      string
	ComponentPkg string
}

type xmlElement struct {
	path  string
	attrs map[string]string
	text  string
}

func walkXML(data []byte, root string, visit func(xmlElement) error) error {
	if int64(len(data)) > maxPkgMetadataBytes {
		return errors.New("file is too large")
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	var stack []string
	var open []*xmlElement
	sawRoot := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if len(stack) == 0 {
				if sawRoot || t.Name.Local != root {
					return fmt.Errorf("root element is not %s", root)
				}
				sawRoot = true
			}
			stack = append(stack, t.Name.Local)
			e := &xmlElement{path: strings.Join(stack, "/"), attrs: map[string]string{}}
			for _, a := range t.Attr {
				if _, dup := e.attrs[a.Name.Local]; dup {
					return fmt.Errorf("duplicate attribute %s", a.Name.Local)
				}
				e.attrs[a.Name.Local] = a.Value
			}
			open = append(open, e)
		case xml.CharData:
			if len(open) > 0 {
				open[len(open)-1].text += string(t)
			}
		case xml.EndElement:
			e := open[len(open)-1]
			open, stack = open[:len(open)-1], stack[:len(stack)-1]
			e.text = strings.TrimSpace(e.text)
			if err := visit(*e); err != nil {
				return err
			}
		case xml.Directive:
			return errors.New("XML directives are not allowed")
		}
	}
	if !sawRoot {
		return fmt.Errorf("no %s element", root)
	}
	return nil
}

func parseAppStoreDistribution(data []byte) (appStoreDistribution, error) {
	var d appStoreDistribution
	var products, components, bundles, locations int
	requireScripts, bundleVersion := "", ""
	var refIDs []string
	err := walkXML(data, "installer-gui-script", func(e xmlElement) error {
		name := e.path[strings.LastIndex(e.path, "/")+1:]
		if name == "script" {
			return errors.New("it contains a script")
		}
		for k := range e.attrs {
			if k == "script" || strings.HasSuffix(k, "-script") {
				return fmt.Errorf("it has a %s attribute", k)
			}
		}
		if name == "pkg-ref" {
			refIDs = append(refIDs, e.attrs["id"])
		}
		switch e.path {
		case "installer-gui-script/options":
			requireScripts = e.attrs["require-scripts"]
		case "installer-gui-script/product":
			products++
			d.BundleID, d.Version = e.attrs["id"], e.attrs["version"]
		case "installer-gui-script/pkg-ref":
			if e.text != "" {
				components++
				comp, ok := strings.CutPrefix(e.text, "#")
				if !ok {
					return errors.New("the component package is not inside the package")
				}
				d.ComponentPkg = comp
			}
		case "installer-gui-script/pkg-ref/bundle-version/bundle":
			bundles++
			name, ok := strings.CutSuffix(e.attrs["path"], ".app")
			if !ok {
				return fmt.Errorf("bundle path %q is not an app", e.attrs["path"])
			}
			d.AppName = name
			refIDs = append(refIDs, e.attrs["id"])
			bundleVersion = e.attrs["CFBundleShortVersionString"]
		case "installer-gui-script/choice":
			if loc, ok := e.attrs["customLocation"]; ok {
				locations++
				if loc != applicationsPath {
					return fmt.Errorf("it installs to %q", loc)
				}
			}
		}
		return nil
	})
	if err != nil {
		return appStoreDistribution{}, verifyFailed("Distribution: %v", err)
	}
	switch {
	case requireScripts != "false":
		return appStoreDistribution{}, verifyFailed(`Distribution: require-scripts is not "false"`)
	case products != 1 || !validBundleID(d.BundleID) || !validPkgVersion(d.Version):
		return appStoreDistribution{}, verifyFailed("Distribution: it does not name exactly one product with an id and version")
	case components != 1 || !componentPkgRe.MatchString(d.ComponentPkg):
		return appStoreDistribution{}, verifyFailed("Distribution: it does not reference exactly one component package")
	case bundles != 1 || !validAppName(d.AppName):
		return appStoreDistribution{}, verifyFailed("Distribution: it does not name exactly one app")
	case bundleVersion != "" && bundleVersion != d.Version:
		return appStoreDistribution{}, verifyFailed("Distribution: the app version %q is not the product version %q", bundleVersion, d.Version)
	case locations == 0:
		return appStoreDistribution{}, verifyFailed("Distribution: it does not install to /Applications")
	}
	for _, id := range refIDs {
		if id != d.BundleID {
			return appStoreDistribution{}, verifyFailed("Distribution: it references %q besides %q", id, d.BundleID)
		}
	}
	return d, nil
}

type appStorePackageInfo struct {
	Identifier      string
	Version         string
	InstallLocation string
	BundlePath      string
	BundleID        string
	BundleVersion   string
}

func parseAppStorePackageInfo(data []byte) (appStorePackageInfo, error) {
	var p appStorePackageInfo
	bundles := 0
	err := walkXML(data, "pkg-info", func(e xmlElement) error {
		switch {
		case e.path == "pkg-info":
			p.Identifier, p.Version, p.InstallLocation = e.attrs["identifier"], e.attrs["version"], e.attrs["install-location"]
		case e.path == "pkg-info/scripts" || strings.HasPrefix(e.path, "pkg-info/scripts/"):
			return errors.New("it has scripts")
		case e.path == "pkg-info/bundle":
			bundles++
			p.BundlePath, p.BundleID, p.BundleVersion = e.attrs["path"], e.attrs["id"], e.attrs["CFBundleShortVersionString"]
		}
		return nil
	})
	if err != nil {
		return appStorePackageInfo{}, verifyFailed("PackageInfo: %v", err)
	}
	if bundles != 1 {
		return appStorePackageInfo{}, verifyFailed("PackageInfo: it does not name exactly one bundle")
	}
	return p, nil
}

func checkAppStorePackageInfo(p appStorePackageInfo, d appStoreDistribution) error {
	switch {
	case p.Identifier != d.BundleID:
		return verifyFailed("PackageInfo identifier %q is not %q", p.Identifier, d.BundleID)
	case p.Version != d.Version:
		return verifyFailed("PackageInfo version %q is not %q", p.Version, d.Version)
	case p.InstallLocation != applicationsPath:
		return verifyFailed("PackageInfo install-location %q is not %s", p.InstallLocation, applicationsPath)
	case p.BundlePath != "./"+d.AppName+".app":
		return verifyFailed("PackageInfo bundle path %q is not ./%s.app", p.BundlePath, d.AppName)
	case p.BundleID != d.BundleID:
		return verifyFailed("PackageInfo bundle id %q is not %q", p.BundleID, d.BundleID)
	case p.BundleVersion != "" && p.BundleVersion != d.Version:
		return verifyFailed("PackageInfo bundle version %q is not %q", p.BundleVersion, d.Version)
	}
	return nil
}

const (
	modeTypeMask  = 0o170000
	modeDir       = 0o040000
	modeRegular   = 0o100000
	modeSymlink   = 0o120000
	modeSetIDBits = 0o6000
)

func checkLsbom(r io.Reader, appName string) (int64, error) {
	root := "./" + appName + ".app"
	entries := 0
	var total int64
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			return 0, verifyFailed("Bom: unexpected line %q", line)
		}
		p, modeText, sizeText := fields[0], fields[1], fields[2]
		mode, err := strconv.ParseUint(modeText, 8, 32)
		if err != nil {
			return 0, verifyFailed("Bom: unreadable mode %q", modeText)
		}
		if p != "." {
			if p != root && !strings.HasPrefix(p, root+"/") {
				return 0, verifyFailed("Bom: %q is outside %s", p, root)
			}
			for _, part := range strings.Split(p, "/")[1:] {
				if part == ".." || part == "." || part == "" {
					return 0, verifyFailed("Bom: %q is not a clean path", p)
				}
			}
		}
		switch mode & modeTypeMask {
		case modeDir, modeRegular, modeSymlink:
		default:
			return 0, verifyFailed("Bom: %q is a special file", p)
		}
		if mode&modeSetIDBits != 0 {
			return 0, verifyFailed("Bom: %q is setuid or setgid", p)
		}
		if sizeText != "" {
			size, err := strconv.ParseInt(sizeText, 10, 64)
			if err != nil || size < 0 || size > maxAppStorePkgBytes*8 || total > maxAppStorePkgBytes*8-size {
				return 0, verifyFailed("Bom: unreadable size %q", sizeText)
			}
			total += size
		}
		if entries++; entries > maxPayloadEntries {
			return 0, verifyFailed("Bom: it lists too many files")
		}
	}
	if err := sc.Err(); err != nil {
		return 0, verifyFailed("Bom: %v", err)
	}
	if entries < 2 {
		return 0, verifyFailed("Bom: it lists no app")
	}
	return total, nil
}

func appMainRunning(psOut, executable string) bool {
	for _, line := range strings.Split(psOut, "\n") {
		if strings.EqualFold(strings.TrimSpace(line), executable) {
			return true
		}
	}
	return false
}

func parseUserCacheDir(out string) (string, error) {
	dir := strings.TrimSpace(out)
	trimmed := strings.TrimSuffix(dir, "/")
	if !strings.HasSuffix(dir, "/") || path.Clean(trimmed) != trimmed ||
		(!strings.HasPrefix(trimmed, "/var/folders/") && !strings.HasPrefix(trimmed, "/private/var/folders/")) {
		return "", fmt.Errorf("unexpected user cache directory %q", dir)
	}
	return trimmed, nil
}

const (
	appStoreAskScript = `on run argv
	set appName to item 1 of argv
	set quitLabel to "Quit " & appName & " and Update"
	set msg to "An update for " & appName & " is ready to install. " & appName & " needs to quit first."
	set r to missing value
	if (count of argv) > 1 then
		try
			set r to display dialog msg with title "PatchMon" buttons {"Later", quitLabel} default button quitLabel with icon (POSIX file (item 2 of argv)) giving up after 600
		end try
	end if
	if r is missing value then set r to display dialog msg with title "PatchMon" buttons {"Later", quitLabel} default button quitLabel giving up after 600
	if gave up of r then return "timeout"
	if button returned of r is quitLabel then return "quit"
	return "later"
end run`
	appStoreQuitScript = `on run argv
	set bundleID to item 1 of argv
	try
		if application id bundleID is running then tell application id bundleID to quit
	end try
	return "sent"
end run`
)

func appStoreAskArgs(appName, icon string) ([]string, error) {
	if !validAppName(appName) {
		return nil, fmt.Errorf("invalid app name %q", appName)
	}
	argv := []string{"osascript", "-e", appStoreAskScript, appName}
	if icon != "" {
		if !validIconPath(appName, icon) {
			return nil, fmt.Errorf("invalid icon path %q", icon)
		}
		argv = append(argv, icon)
	}
	return argv, nil
}

func appIconPath(appName, iconFile string) string {
	if !strings.HasSuffix(iconFile, ".icns") {
		iconFile += ".icns"
	}
	if !validAppName(appName) || !validAppName(strings.TrimSuffix(iconFile, ".icns")) {
		return ""
	}
	return path.Join(applicationsPath, appName+".app", "Contents", "Resources", iconFile)
}

func validIconPath(appName, p string) bool {
	return p != "" && path.Clean(p) == p && appIconPath(appName, path.Base(p)) == p
}

func appStoreOpenArgs(bundleID string) ([]string, error) {
	if !validBundleID(bundleID) {
		return nil, fmt.Errorf("invalid bundle identifier %q", bundleID)
	}
	return []string{"open", "-b", bundleID}, nil
}

func appStoreQuitArgs(bundleID string) ([]string, error) {
	if !validBundleID(bundleID) {
		return nil, fmt.Errorf("invalid bundle identifier %q", bundleID)
	}
	return []string{"osascript", "-e", appStoreQuitScript, bundleID}, nil
}

func parseAskAnswer(out string) string {
	switch a := strings.TrimSpace(out); a {
	case askQuit, askLater, askTimeout:
		return a
	}
	return ""
}

type masStep struct {
	User ConsoleUser
	Step string
	Arg  string
	Icon string
}

func parseMasStepArgs(args []string, lookup func(uid string) (*user.User, error)) (masStep, error) {
	if len(args) != 4 && (len(args) != 5 || args[2] != masStepAsk) {
		return masStep{}, errors.New("expected UID GID STEP ARG")
	}
	step, arg, icon := args[2], args[3], ""
	if len(args) == 5 {
		icon = args[4]
	}
	adamID := "1"
	switch step {
	case masStepCollect:
		adamID = arg
	case masStepAsk:
		if _, err := appStoreAskArgs(arg, icon); err != nil {
			return masStep{}, err
		}
	case masStepQuit, masStepOpen:
		if !validBundleID(arg) {
			return masStep{}, fmt.Errorf("invalid bundle identifier %q", arg)
		}
	case masStepRegister:
		if _, ok := appStoreTargetName(arg); !ok {
			return masStep{}, fmt.Errorf("invalid app path %q", arg)
		}
	default:
		return masStep{}, fmt.Errorf("unknown step %q", step)
	}
	cu, err := ParseMasAsUserArgs(args[0], args[1], adamID, lookup)
	if err != nil {
		return masStep{}, err
	}
	return masStep{User: cu, Step: step, Arg: arg, Icon: icon}, nil
}

const (
	appStoreHandoverMagic = "PATCHMON-APPSTORE-1\n"
	frameKindPkg          = 'P'
	frameKindReceipt      = 'R'
	frameKindNone         = 'Z'
)

var errNothingCaptured = errors.New("nothing captured")

func writeHandoverMagic(w io.Writer) error {
	_, err := io.WriteString(w, appStoreHandoverMagic)
	return err
}

func writeFrame(w io.Writer, kind byte, size int64, r io.Reader) error {
	var hdr [9]byte
	hdr[0] = kind
	binary.BigEndian.PutUint64(hdr[1:], uint64(size))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if size == 0 {
		return nil
	}
	_, err := io.CopyN(w, r, size)
	return err
}

func readFrameHeader(r io.Reader) (byte, int64, error) {
	var hdr [9]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, 0, err
	}
	n := binary.BigEndian.Uint64(hdr[1:])
	if n > uint64(maxAppStorePkgBytes) {
		return 0, 0, fmt.Errorf("frame of %d bytes is over the limit", n)
	}
	return hdr[0], int64(n), nil
}

type handoverSink func(kind byte, size int64) (io.Writer, error)

func readAppStoreHandover(r io.Reader, sink handoverSink) error {
	br := bufio.NewReader(r)
	magic := make([]byte, len(appStoreHandoverMagic))
	if _, err := io.ReadFull(br, magic); err != nil || string(magic) != appStoreHandoverMagic {
		return errors.New("the user side did not start the handover")
	}
	for i, want := range []byte{frameKindPkg, frameKindReceipt} {
		kind, size, err := readFrameHeader(br)
		if err != nil {
			return fmt.Errorf("handover: %w", err)
		}
		if i == 0 && kind == frameKindNone && size == 0 {
			return errNothingCaptured
		}
		if kind != want {
			return fmt.Errorf("handover: unexpected frame %q", kind)
		}
		limit := maxAppStorePkgBytes
		if kind == frameKindReceipt {
			limit = maxAppStoreReceiptBytes
		}
		if size <= 0 || size > limit {
			return fmt.Errorf("handover: %d bytes is outside the limit for %q", size, kind)
		}
		w, err := sink(kind, size)
		if err != nil {
			return err
		}
		n, err := io.CopyN(w, br, size)
		if err != nil {
			return fmt.Errorf("handover: got %d of %d bytes: %w", n, size, err)
		}
	}
	return nil
}
