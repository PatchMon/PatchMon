package commands

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/config"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/macos"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/system"

	"github.com/spf13/cobra"
)

var (
	enrollURL           string
	enrollSkipSSL       bool
	enrollBootstrapIn   bool
	enrollAutoKey       string
	enrollAutoSecretIn  bool
	enrollCodeIn        bool
	enrollManagedPrefs  bool
	enrollForce         bool
	enrollFriendlyName  string
	enrollNoServiceKick bool
	enrollMacTools      bool
)

var enrollCmd = &cobra.Command{
	Use:          "enroll",
	Short:        "Enrol this Mac with a PatchMon server",
	SilenceUsage: true,
	Hidden:       runtime.GOOS != "darwin",
	Long: `Enrol this Mac with a PatchMon server and write config.yml and credentials.yml.

Secrets are read from standard input, never from arguments:
  patchmon-agent enroll --url https://patchmon.example.com --bootstrap-token-stdin
  patchmon-agent enroll --url https://patchmon.example.com --auto-enroll-key KEY --auto-enroll-secret-stdin
  patchmon-agent enroll --enrollment-code-stdin
  patchmon-agent enroll --from-managed-prefs`,
	RunE: func(cmd *cobra.Command, _ []string) error {
		if runtime.GOOS != "darwin" {
			return fmt.Errorf("%s is only supported on macOS", cmd.CommandPath())
		}
		if err := checkPrivilege(); err != nil {
			return err
		}
		opts, err := enrollOptionsFromFlags(os.Stdin)
		if err != nil {
			return err
		}
		if err := runEnrollment(context.Background(), opts); err != nil {
			return err
		}
		fmt.Println("Enrolled successfully")
		if !enrollNoServiceKick {
			if err := launchdKickstartIfInstalled(); err != nil {
				fmt.Fprintf(os.Stderr, "warning: could not restart the PatchMon service: %v\n", err)
			}
		}
		return nil
	},
}

func init() {
	f := enrollCmd.Flags()
	f.StringVar(&enrollURL, "url", "", "PatchMon server URL")
	f.BoolVar(&enrollSkipSSL, "skip-ssl-verify", false, "skip TLS certificate verification")
	f.BoolVar(&enrollBootstrapIn, "bootstrap-token-stdin", false, "read a bootstrap token from stdin")
	f.StringVar(&enrollAutoKey, "auto-enroll-key", "", "auto-enrolment token key")
	f.BoolVar(&enrollAutoSecretIn, "auto-enroll-secret-stdin", false, "read the auto-enrolment token secret from stdin")
	f.BoolVar(&enrollCodeIn, "enrollment-code-stdin", false, "read an enrolment code from the PatchMon UI from stdin")
	f.BoolVar(&enrollManagedPrefs, "from-managed-prefs", false, "read enrolment settings from the net.patchmon.agent managed preferences")
	f.BoolVar(&enrollForce, "force", false, "replace existing credentials")
	f.StringVar(&enrollFriendlyName, "friendly-name", "", "host name to register (auto-enrolment only; defaults to the hostname)")
	f.BoolVar(&enrollNoServiceKick, "no-restart", false, "do not restart the PatchMon service after enrolling")
	f.BoolVar(&enrollMacTools, "install-mac-tools", false, "let the agent install Homebrew and mas if they are missing")
	rootCmd.AddCommand(enrollCmd)
}

type enrollOptions struct {
	ServerURL        string
	SkipSSLVerify    bool
	BootstrapToken   string
	AutoEnrollKey    string
	AutoEnrollSecret string
	FriendlyName     string
	Force            bool
	Method           string
	InstallMacTools  bool
}

type enrollmentCode struct {
	URL           string `json:"url"`
	Token         string `json:"token"`
	SkipSSLVerify bool   `json:"skip_ssl_verify"`
	MacTools      bool   `json:"mac_tools"`
}

func enrollOptionsFromFlags(stdin io.Reader) (enrollOptions, error) {
	modes := 0
	for _, set := range []bool{enrollBootstrapIn, enrollAutoSecretIn, enrollCodeIn, enrollManagedPrefs} {
		if set {
			modes++
		}
	}
	if modes != 1 {
		return enrollOptions{}, errors.New("choose exactly one of --bootstrap-token-stdin, --auto-enroll-secret-stdin, --enrollment-code-stdin or --from-managed-prefs")
	}
	opts := enrollOptions{SkipSSLVerify: enrollSkipSSL, FriendlyName: enrollFriendlyName, Force: enrollForce, InstallMacTools: enrollMacTools}

	switch {
	case enrollManagedPrefs:
		prefs, err := macos.LoadManagedPrefs()
		if err != nil {
			return opts, fmt.Errorf("read managed preferences: %w", err)
		}
		managed, err := enrollOptionsFromManagedPrefs(prefs)
		if err != nil {
			return opts, err
		}
		managed.SkipSSLVerify = managed.SkipSSLVerify || opts.SkipSSLVerify
		managed.FriendlyName, managed.Force = opts.FriendlyName, opts.Force
		managed.InstallMacTools = managed.InstallMacTools || opts.InstallMacTools
		return managed, nil
	case enrollCodeIn:
		raw, err := readSecretLine(stdin)
		if err != nil {
			return opts, err
		}
		code, err := decodeEnrollmentCode(raw)
		if err != nil {
			return opts, err
		}
		opts.ServerURL = code.URL
		opts.BootstrapToken = code.Token
		opts.SkipSSLVerify = opts.SkipSSLVerify || code.SkipSSLVerify
		opts.InstallMacTools = opts.InstallMacTools || code.MacTools
		opts.Method = enrolMethodCode
	case enrollBootstrapIn:
		token, err := readSecretLine(stdin)
		if err != nil {
			return opts, err
		}
		opts.ServerURL = enrollURL
		opts.BootstrapToken = token
		opts.Method = enrolMethodBootstrap
	case enrollAutoSecretIn:
		if strings.TrimSpace(enrollAutoKey) == "" {
			return opts, errors.New("--auto-enroll-secret-stdin needs --auto-enroll-key")
		}
		secret, err := readSecretLine(stdin)
		if err != nil {
			return opts, err
		}
		opts.ServerURL = enrollURL
		opts.AutoEnrollKey = strings.TrimSpace(enrollAutoKey)
		opts.AutoEnrollSecret = secret
		opts.Method = enrolMethodAuto
	}

	serverURL, err := normaliseServerURL(opts.ServerURL)
	if err != nil {
		return opts, err
	}
	opts.ServerURL = serverURL
	return opts, nil
}

// enrollOptionsFromManagedPrefs is the one path from MDM preferences to
// enrolment options, shared by `enroll --from-managed-prefs` and serve.
func enrollOptionsFromManagedPrefs(prefs macos.ManagedPrefs) (enrollOptions, error) {
	if !prefs.Complete() {
		return enrollOptions{}, errors.New("managed preferences need ServerURL, AutoEnrollKey and AutoEnrollSecret")
	}
	serverURL, err := normaliseServerURL(prefs.ServerURL)
	if err != nil {
		return enrollOptions{}, fmt.Errorf("managed preferences: %w", err)
	}
	return enrollOptions{
		ServerURL:        serverURL,
		SkipSSLVerify:    prefs.SkipSSLVerify,
		AutoEnrollKey:    prefs.AutoEnrollKey,
		AutoEnrollSecret: prefs.AutoEnrollSecret,
		Method:           enrolMethodAuto,
	}, nil
}

func readSecretLine(r io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, 8192)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read stdin: %w", err)
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return "", errors.New("expected a secret on stdin, got nothing")
	}
	return line, nil
}

func decodeEnrollmentCode(code string) (enrollmentCode, error) {
	code = strings.TrimRight(strings.TrimSpace(code), "=")
	data, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil {
		return enrollmentCode{}, errors.New("enrolment code is not valid base64url")
	}
	var c enrollmentCode
	if err := json.Unmarshal(data, &c); err != nil {
		return enrollmentCode{}, errors.New("enrolment code does not contain valid JSON")
	}
	if strings.TrimSpace(c.Token) == "" {
		return enrollmentCode{}, errors.New("enrolment code has no token")
	}
	if _, err := normaliseServerURL(c.URL); err != nil {
		return enrollmentCode{}, fmt.Errorf("enrolment code: %w", err)
	}
	return c, nil
}

func normaliseServerURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("server URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid server URL %q: must be http:// or https:// with a host", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid server URL %q: credentials, query and fragment are not allowed", raw)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func newEnrollHTTPClient(skipSSLVerify bool) *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: skipSSLVerify},
		},
	}
}

type enrollResult struct {
	APIID  string
	APIKey string
	HostID string
}

func postEnrollJSON(ctx context.Context, hc *http.Client, endpoint string, headers map[string]string, body any, want ...int) ([]byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach %s: %w", endpoint, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	for _, code := range want {
		if resp.StatusCode == code {
			return data, nil
		}
	}
	var e struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(data, &e)
	msg := strings.TrimSpace(e.Error + " " + e.Message)
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return nil, fmt.Errorf("server returned %d: %s", resp.StatusCode, msg)
}

func exchangeBootstrapToken(ctx context.Context, hc *http.Client, serverURL, token string) (enrollResult, error) {
	data, err := postEnrollJSON(ctx, hc, serverURL+"/api/v1/hosts/bootstrap/exchange", nil, map[string]string{"token": token}, http.StatusOK)
	if err != nil {
		return enrollResult{}, fmt.Errorf("bootstrap token exchange failed: %w", err)
	}
	var r struct {
		APIID  string `json:"apiId"`
		APIKey string `json:"apiKey"`
	}
	if err := json.Unmarshal(data, &r); err != nil || r.APIID == "" || r.APIKey == "" {
		return enrollResult{}, errors.New("bootstrap token exchange returned no credentials")
	}
	return enrollResult{APIID: r.APIID, APIKey: r.APIKey}, nil
}

type autoEnrollRequest struct {
	FriendlyName string         `json:"friendly_name"`
	MachineID    string         `json:"machine_id"`
	HostID       string         `json:"host_id,omitempty"`
	Metadata     map[string]any `json:"metadata"`
}

func autoEnroll(ctx context.Context, hc *http.Client, serverURL, key, secret string, body autoEnrollRequest) (enrollResult, error) {
	headers := map[string]string{"X-Auto-Enrollment-Key": key, "X-Auto-Enrollment-Secret": secret}
	data, err := postEnrollJSON(ctx, hc, serverURL+"/api/v1/auto-enrollment/enroll", headers, body, http.StatusOK, http.StatusCreated)
	if err != nil {
		return enrollResult{}, fmt.Errorf("auto-enrolment failed: %w", err)
	}
	return parseAutoEnrollResponse(data)
}

func parseAutoEnrollResponse(data []byte) (enrollResult, error) {
	var r struct {
		Host struct {
			ID     string `json:"id"`
			APIID  string `json:"api_id"`
			APIKey string `json:"api_key"`
		} `json:"host"`
	}
	if err := json.Unmarshal(data, &r); err != nil || r.Host.APIID == "" || r.Host.APIKey == "" {
		return enrollResult{}, errors.New("auto-enrolment returned no credentials")
	}
	res := enrollResult{APIID: r.Host.APIID, APIKey: r.Host.APIKey}
	if config.ValidHostID(r.Host.ID) {
		res.HostID = r.Host.ID
	}
	return res, nil
}

func runEnrollment(ctx context.Context, opts enrollOptions) error {
	enrolled := cfgManager.LoadCredentials() == nil
	if err := checkEnrolmentPolicy(enrolled, opts.ServerURL); err != nil {
		return err
	}
	if enrolled && !opts.Force {
		return errors.New("this Mac is already enrolled; use --force to replace its credentials")
	}
	var previous *reenrolmentTarget
	if enrolled {
		cfg, creds := cfgManager.GetConfig(), cfgManager.GetCredentials()
		previous = &reenrolmentTarget{
			ServerURL:     cfg.PatchmonServer,
			APIID:         creds.APIID,
			APIKey:        creds.APIKey,
			SkipSSLVerify: cfg.SkipSSLVerify || client.IsSkipSSLVerifyEnvSet(),
		}
	}
	hc := newEnrollHTTPClient(opts.SkipSSLVerify)

	var (
		res enrollResult
		err error
	)
	if opts.BootstrapToken != "" {
		res, err = exchangeBootstrapToken(ctx, hc, opts.ServerURL, opts.BootstrapToken)
	} else {
		det := system.New(logger)
		hostname, _ := det.GetHostname()
		name := strings.TrimSpace(opts.FriendlyName)
		if name == "" {
			name = hostname
		}
		osType, osVersion, _ := det.DetectOS()
		res, err = autoEnroll(ctx, hc, opts.ServerURL, opts.AutoEnrollKey, opts.AutoEnrollSecret, autoEnrollRequest{
			FriendlyName: name,
			MachineID:    det.GetMachineID(),
			HostID:       cfgManager.GetHostID(),
			Metadata: map[string]any{
				"hostname":     hostname,
				"ip_address":   det.GetIPAddress(),
				"os_info":      strings.TrimSpace(osType + " " + osVersion),
				"architecture": det.GetArchitecture(),
			},
		})
	}
	if err != nil {
		return err
	}
	if previous != nil {
		notifyReenrolment(ctx, *previous, opts)
	}

	cfgManager.GetConfig().SkipSSLVerify = opts.SkipSSLVerify
	if err := configureCreds(res.APIID, res.APIKey, opts.ServerURL, res.HostID); err != nil {
		// Credentials are already on disk when only the connectivity test failed.
		if cfgManager.LoadCredentials() == nil && cfgManager.GetCredentials().APIID == res.APIID {
			logger.WithError(err).Warn("Enrolled, but the first connectivity test failed")
			return persistMacToolsRequest(opts.InstallMacTools)
		}
		return err
	}
	return persistMacToolsRequest(opts.InstallMacTools)
}

func persistMacToolsRequest(requested bool) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	if requested {
		if err := cfgManager.SetMacOSInstallTools(true); err != nil {
			return fmt.Errorf("save macos.install_tools: %w", err)
		}
	}
	applyManagedMacToolsPolicy()
	return nil
}

// applyManagedMacToolsPolicy makes a profile's InstallMacTools, true or false,
// override config.yml. An absent key leaves config.yml alone.
func applyManagedMacToolsPolicy() {
	enabled, set, err := macos.LoadMacToolsPolicy()
	if err != nil {
		logger.WithField("error", logutil.Sanitize(err.Error())).Warn("Ignoring InstallMacTools in untrusted managed preferences")
		return
	}
	if !set || enabled == cfgManager.GetMacOSInstallTools() {
		return
	}
	if err := cfgManager.SetMacOSInstallTools(enabled); err != nil {
		logger.WithError(err).Warn("Failed to apply InstallMacTools from managed preferences")
	}
}

const (
	enrolMethodCode      = "enrolment-code"
	enrolMethodBootstrap = "bootstrap-token"
	enrolMethodAuto      = "auto-enrol"
)

var (
	loadEnrolmentPolicy      = macos.LoadEnrolmentPolicy
	reenrolmentNoticeTimeout = 10 * time.Second
)

func checkEnrolmentPolicy(enrolled bool, serverURL string) error {
	policy, err := loadEnrolmentPolicy()
	if err != nil {
		logger.WithField("error", logutil.Sanitize(err.Error())).Warn("Ignoring the enrolment lock in untrusted managed preferences")
		return nil
	}
	return enrolmentLockError(policy, enrolled, serverURL)
}

func enrolmentLockError(policy macos.EnrolmentPolicy, enrolled bool, serverURL string) error {
	if !policy.Locked {
		return nil
	}
	if policy.ServerURL == "" {
		if enrolled {
			return macos.ErrEnrolmentLocked
		}
		return nil
	}
	pinned, err := normaliseServerURL(policy.ServerURL)
	if err != nil || pinned != serverURL {
		return fmt.Errorf("%w (the profile allows enrolment only with %s)", macos.ErrEnrolmentLocked, policy.ServerURL)
	}
	return nil
}

func refuseIfEnrolmentLocked() error {
	locked, err := macos.EnrolmentLocked()
	if err != nil {
		logger.WithField("error", logutil.Sanitize(err.Error())).Warn("Ignoring the enrolment lock in untrusted managed preferences")
		return nil
	}
	if locked {
		return macos.ErrEnrolmentLocked
	}
	return nil
}

type reenrolmentTarget struct {
	ServerURL     string
	APIID         string
	APIKey        string
	SkipSSLVerify bool
}

type reenrolmentNotice struct {
	NewServerURL string `json:"new_server_url"`
	SameServer   bool   `json:"same_server"`
	MacOSUser    string `json:"macos_user"`
	AgentVersion string `json:"agent_version"`
	Method       string `json:"method"`
}

func newReenrolmentNotice(current reenrolmentTarget, opts enrollOptions) reenrolmentNotice {
	method := opts.Method
	if method == "" {
		method = enrolMethodAuto
		if opts.BootstrapToken != "" {
			method = enrolMethodBootstrap
		}
	}
	currentURL, err := normaliseServerURL(current.ServerURL)
	return reenrolmentNotice{
		NewServerURL: opts.ServerURL,
		SameServer:   err == nil && currentURL == opts.ServerURL,
		MacOSUser:    reenrolmentUser(),
		AgentVersion: pkgversion.Version,
		Method:       method,
	}
}

func reenrolmentUser() string {
	if u := strings.TrimSpace(os.Getenv("SUDO_USER")); u != "" {
		return u
	}
	if runtime.GOOS == "darwin" {
		if u, err := macos.CurrentConsoleUser(); err == nil && u.Name != "" {
			return u.Name
		}
	}
	return "unknown"
}

func sendReenrolmentNotice(ctx context.Context, current reenrolmentTarget, notice reenrolmentNotice) error {
	serverURL, err := normaliseServerURL(current.ServerURL)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, reenrolmentNoticeTimeout)
	defer cancel()
	headers := map[string]string{"X-API-ID": current.APIID, "X-API-KEY": current.APIKey}
	hc := newEnrollHTTPClient(current.SkipSSLVerify)
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	_, err = postEnrollJSON(ctx, hc, serverURL+"/api/v1/hosts/reenrolment-notice", headers, notice,
		http.StatusOK, http.StatusCreated, http.StatusAccepted, http.StatusNoContent)
	return err
}

func notifyReenrolment(ctx context.Context, current reenrolmentTarget, opts enrollOptions) {
	if err := sendReenrolmentNotice(ctx, current, newReenrolmentNotice(current, opts)); err != nil {
		msg := logutil.Sanitize(err.Error())
		logger.WithField("error", msg).Warn("Could not notify the current server of re-enrolment")
		fmt.Fprintf(os.Stderr, "notice: could not notify the current PatchMon server of this re-enrolment: %s\n", msg)
		return
	}
	logger.Info("Notified the current server of re-enrolment")
}
