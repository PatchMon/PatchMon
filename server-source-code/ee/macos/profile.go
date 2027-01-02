package macos

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"strconv"

	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

const macOSAgentLabel = "net.patchmon.agent"

var macOSProfileNamespace = uuid.NewSHA1(uuid.NameSpaceDNS, []byte("macos-profile.agent.patchmon.net"))

func agentServerSettings(r *http.Request, settings *store.SettingsStore) (serverURL string, skipSSLVerify bool) {
	stored := ""
	if settings != nil {
		if s, _ := settings.GetFirst(r.Context()); s != nil {
			stored = s.ServerURL
			skipSSLVerify = s.IgnoreSSLSelfSigned
		}
	}
	return handler.EffectiveServerURL(r, stored), skipSSLVerify
}

type enrollmentCodePayload struct {
	URL           string `json:"url"`
	Token         string `json:"token"`
	SkipSSLVerify bool   `json:"skip_ssl_verify"`
	MacTools      bool   `json:"mac_tools"`
}

func encodeEnrollmentCode(p enrollmentCodePayload) (string, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func isDirectHostToken(metadata []byte) bool {
	var meta struct {
		IntegrationType string `json:"integration_type"`
	}
	return json.Unmarshal(metadata, &meta) == nil && meta.IntegrationType == "direct-host"
}

type macOSProfileParams struct {
	TokenID         string
	TokenName       string
	ServerURL       string
	TokenKey        string
	TokenSecret     string
	SkipSSLVerify   bool
	LockEnrolment   bool
	InstallMacTools bool
}

type plistEntry struct {
	Key   string
	Value interface{}
}

type plistDict []plistEntry

func macOSProfileUUID(tokenID, part string) string {
	return uuid.NewSHA1(macOSProfileNamespace, []byte(tokenID+"/"+part)).String()
}

func buildMacOSProfile(p macOSProfileParams) ([]byte, error) {
	baseID := macOSAgentLabel + ".profile." + p.TokenID
	settings := plistDict{
		{"ServerURL", p.ServerURL},
		{"AutoEnrollKey", p.TokenKey},
		{"AutoEnrollSecret", p.TokenSecret},
		{"SkipSSLVerify", p.SkipSSLVerify},
	}
	if p.LockEnrolment {
		settings = append(settings, plistEntry{"EnrolmentLocked", true})
	}
	if p.InstallMacTools {
		settings = append(settings, plistEntry{"InstallMacTools", true})
	}
	prefs := plistDict{
		{"PayloadType", "com.apple.ManagedClient.preferences"},
		{"PayloadVersion", 1},
		{"PayloadIdentifier", baseID + ".preferences"},
		{"PayloadUUID", macOSProfileUUID(p.TokenID, "preferences")},
		{"PayloadDisplayName", "PatchMon Agent settings"},
		{"PayloadContent", plistDict{
			{macOSAgentLabel, plistDict{
				{"Forced", []interface{}{
					plistDict{{"mcx_preference_settings", settings}},
				}},
			}},
		}},
	}
	loginItems := plistDict{
		{"PayloadType", "com.apple.servicemanagement"},
		{"PayloadVersion", 1},
		{"PayloadIdentifier", baseID + ".servicemanagement"},
		{"PayloadUUID", macOSProfileUUID(p.TokenID, "servicemanagement")},
		{"PayloadDisplayName", "PatchMon Agent background service"},
		{"Rules", []interface{}{
			plistDict{
				{"RuleType", "Label"},
				{"RuleValue", macOSAgentLabel},
				{"Comment", "PatchMon Agent"},
			},
		}},
	}
	profile := plistDict{
		{"PayloadContent", []interface{}{prefs, loginItems}},
		{"PayloadDescription", "Enrols this Mac with PatchMon using an auto-enrolment token."},
		{"PayloadDisplayName", "PatchMon Agent (" + p.TokenName + ")"},
		{"PayloadIdentifier", baseID},
		{"PayloadOrganization", "PatchMon"},
		{"PayloadScope", "System"},
		{"PayloadType", "Configuration"},
		{"PayloadUUID", macOSProfileUUID(p.TokenID, "profile")},
		{"PayloadVersion", 1},
	}

	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n")
	if err := writePlistValue(&b, profile); err != nil {
		return nil, err
	}
	b.WriteString("</plist>\n")
	return b.Bytes(), nil
}

func writePlistValue(b *bytes.Buffer, v interface{}) error {
	switch val := v.(type) {
	case string:
		return writePlistElement(b, "string", val)
	case int:
		b.WriteString("<integer>" + strconv.Itoa(val) + "</integer>\n")
	case bool:
		if val {
			b.WriteString("<true/>\n")
		} else {
			b.WriteString("<false/>\n")
		}
	case plistDict:
		b.WriteString("<dict>\n")
		for _, e := range val {
			if err := writePlistElement(b, "key", e.Key); err != nil {
				return err
			}
			if err := writePlistValue(b, e.Value); err != nil {
				return err
			}
		}
		b.WriteString("</dict>\n")
	case []interface{}:
		b.WriteString("<array>\n")
		for _, item := range val {
			if err := writePlistValue(b, item); err != nil {
				return err
			}
		}
		b.WriteString("</array>\n")
	default:
		return fmt.Errorf("plist: unsupported type %T", v)
	}
	return nil
}

func writePlistElement(b *bytes.Buffer, tag, text string) error {
	b.WriteString("<" + tag + ">")
	if err := xml.EscapeText(b, []byte(text)); err != nil {
		return err
	}
	b.WriteString("</" + tag + ">\n")
	return nil
}
