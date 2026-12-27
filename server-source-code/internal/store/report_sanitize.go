package store

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// nulEscape is the JSON encoding of U+0000. Because all four hex digits are
// zero there is no case variance to match on.
const nulEscape = `\u0000`

// sanitizeText strips NUL and repairs invalid UTF-8 in an agent-supplied
// string.
//
// PostgreSQL cannot store U+0000 in either target type this package writes to:
// `jsonb` rejects the \u0000 escape with 22P05 (unsupported Unicode escape
// sequence) and `text` rejects the raw byte with 22021. Windows hosts do send
// it — several installers pad registry values such as DisplayVersion with
// trailing NULs, which survive ConvertTo-Json, the agent, and json.Marshal
// here, and then abort the whole report transaction.
//
// Both checks are scans with no allocation on the overwhelmingly common clean
// input, so this is safe to run over every string in every report.
func sanitizeText(s string) string {
	if s == "" {
		return s
	}
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	return s
}

// sanitizeTextMap cleans both keys and values of an agent-supplied map.
// Docker labels and port maps are arbitrary strings set by whoever built the
// image, so neither side can be assumed clean. Rebuilt rather than mutated in
// place because sanitising a key changes its identity.
//
// Two keys differing only by a NUL collapse into one, and the survivor is
// whichever the map range happens to reach last. That is deliberate: the
// alternative is failing the write, which is the exact outage this is here to
// prevent. Losing one absurd duplicate label beats rejecting the host's whole
// payload. The report path has the same hazard on package names and resolves
// it the same way, by deduplicating rather than erroring.
func sanitizeTextMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return m
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[sanitizeText(k)] = sanitizeText(v)
	}
	return out
}

// sanitizeRawJSON cleans a pre-encoded JSON blob that is bound straight to a
// jsonb parameter. A raw 0x00 byte would already have failed json.Valid, so
// the only reachable form is the \u0000 escape. Re-encoding is confined to
// blobs that actually contain one: everything else is returned untouched.
func sanitizeRawJSON(raw json.RawMessage) json.RawMessage {
	if !bytes.Contains(raw, []byte(nulEscape)) {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return raw
	}
	cleaned, err := util.MarshalPlain(scrubJSONValue(v))
	if err != nil {
		return raw
	}
	return cleaned
}

func scrubJSONValue(v any) any {
	switch t := v.(type) {
	case string:
		return sanitizeText(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[sanitizeText(k)] = scrubJSONValue(val)
		}
		return out
	case []any:
		for i := range t {
			t[i] = scrubJSONValue(t[i])
		}
		return t
	default:
		return v
	}
}

// sanitizeReportPayload cleans every agent-supplied string in the payload,
// in place.
//
// This must run AFTER the handler's canonical-hash drift check and BEFORE
// sortReportInputs. The agent hashes the values it collected, so the server
// has to hash the same bytes or every report from an affected host would be
// rejected as a hash mismatch instead of stored. Running before the sort and
// dedup matters too: stripping NUL can make two package names collide, and
// dedupe-by-name downstream is what keeps that from reaching ON CONFLICT.
func sanitizeReportPayload(p *ReportPayload) {
	for i := range p.Packages {
		pkg := &p.Packages[i]
		cleanTexts(maxShortText, &pkg.Name, &pkg.Category, &pkg.CurrentVersion, pkg.AvailableVersion, &pkg.WUAGuid, &pkg.WUAKb, &pkg.WUASeverity,
			&pkg.WUAType, &pkg.WingetID)
		cleanTexts(maxLineText, &pkg.SourceRepository, &pkg.WUASupportURL, &pkg.Homepage, &pkg.DeprecationReason)
		cleanTexts(maxPackageText, &pkg.Description)
		for j := range pkg.WUACategories {
			cleanTexts(maxShortText, &pkg.WUACategories[j])
		}
	}

	for i := range p.Repositories {
		repo := &p.Repositories[i]
		cleanTexts(maxShortText, &repo.Name, &repo.Distribution, &repo.RepoType)
		cleanTexts(maxLineText, &repo.URL, &repo.Components)
	}

	cleanTexts(maxShortText, &p.OSType, &p.OSVersion, &p.IP, &p.Architecture, &p.AgentVersion, &p.MachineID, &p.KernelVersion,
		&p.InstalledKernelVersion, &p.SELinuxStatus, &p.SystemUptime, &p.CPUModel, &p.GatewayIP, &p.PackageManager)
	cleanTexts(maxHostnameText, &p.Hostname)
	cleanTexts(maxLineText, &p.RebootReason)
	p.InstallWarning = normaliseInstallWarning(p.InstallWarning)
	for i := range p.DNSServers {
		cleanTexts(maxHostnameText, &p.DNSServers[i])
	}

	p.DiskDetails = sanitizeRawJSON(p.DiskDetails)
	p.NetworkInterfaces = sanitizeRawJSON(p.NetworkInterfaces)
}

// sanitizeDockerPayload cleans every agent-supplied string in a Docker
// payload, in place.
//
// Same reasoning as sanitizeReportPayload: container, image, volume and
// network fields land in `text` columns and the label / port / option maps are
// marshalled into `jsonb`, so a single NUL anywhere aborts the whole payload
// for that host rather than dropping one field.
//
// Must run AFTER the handler's canonical docker-hash check, for the same
// reason the report path does: the agent hashes the bytes it collected, so
// stripping first would fail every affected host on hash mismatch instead of
// storing its data.
func sanitizeDockerPayload(p *DockerReceivePayload) {
	for i := range p.Containers {
		c := &p.Containers[i]
		cleanTexts(maxShortText, &c.ContainerID, &c.Name, &c.ImageName, &c.ImageTag, &c.ImageRepository, &c.ImageSource, &c.ImageID,
			&c.ImageDigest, &c.Status, &c.State)
		c.Ports = cleanTextMap(c.Ports)
		c.Labels = cleanTextMap(c.Labels)
	}

	for i := range p.Images {
		img := &p.Images[i]
		cleanTexts(maxShortText, &img.Repository, &img.Tag, &img.ImageID, &img.Source, &img.Digest)
	}

	for i := range p.Volumes {
		v := &p.Volumes[i]
		cleanTexts(maxShortText, &v.VolumeID, &v.Name, &v.Driver, &v.Renderer, &v.Scope)
		cleanTexts(maxLineText, &v.Mountpoint)
		v.Labels = cleanTextMap(v.Labels)
		v.Options = cleanTextMap(v.Options)
	}

	for i := range p.Networks {
		n := &p.Networks[i]
		cleanTexts(maxShortText, &n.NetworkID, &n.Name, &n.Driver, &n.Scope)
		n.Labels = cleanTextMap(n.Labels)
		n.IPAM = cleanFreeForm(n.IPAM)
	}
}

// sanitizeComplianceScans cleans every agent-supplied string in a compliance
// submission, in place.
//
// Rule titles, descriptions and findings come from scanner output (OpenSCAP
// content or Docker Bench), which is third-party text this codebase does not
// control, and they land in `text` columns.
//
// Must run AFTER the handler's canonical compliance-hash check, for the same
// reason the report and docker paths do.
func sanitizeComplianceScans(scans []SubmittedScan) {
	for i := range scans {
		s := &scans[i]
		cleanTexts(maxShortText, &s.ProfileName, &s.ProfileType, &s.Status)
		cleanTexts(maxErrorText, &s.Error)
		for j := range s.Results {
			r := &s.Results[j]
			cleanTexts(maxShortText, &r.RuleRef, &r.Severity, &r.Section, &r.Status)
			cleanTexts(maxErrorText, &r.Title)
			cleanTexts(maxRuleText, &r.Description, &r.Finding, &r.Actual, &r.Expected)
			cleanTexts(maxRemediationText, &r.Remediation)
		}
	}
}

const maxInstallWarningRunes = 1024

func normaliseInstallWarning(p *string) *string {
	if p == nil {
		return nil
	}
	s := strings.TrimSpace(sanitizeText(*p))
	if utf8.RuneCountInString(s) > maxInstallWarningRunes {
		s = string([]rune(s)[:maxInstallWarningRunes])
	}
	return &s
}
