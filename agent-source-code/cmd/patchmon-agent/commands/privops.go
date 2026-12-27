package commands

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"patchmon-agent/ee/vulninv"
	"patchmon-agent/internal/harden"
	"patchmon-agent/internal/integrations/compliance"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/packages"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/release"
	"patchmon-agent/internal/system"
	"patchmon-agent/pkg/models"
)

type patchSink interface {
	io.Writer
	WriteString(string)
	Flush()
}

type writerSink struct{ w io.Writer }

func (s writerSink) Write(p []byte) (int, error) { return s.w.Write(p) }
func (s writerSink) WriteString(str string)      { _, _ = io.WriteString(s.w, str) }
func (s writerSink) Flush()                      {}

func toPatchSink(w io.Writer) patchSink {
	if s, ok := w.(patchSink); ok {
		return s
	}
	return writerSink{w: w}
}

const packageNamesRequired = "package_names required for patch_package"

var useHelper = func() bool {
	return runtime.GOOS == "linux" && os.Geteuid() != 0
}

func privRunner() privileged.Runner {
	if useHelper() {
		return privileged.Client{}
	}
	return privileged.Local{Handler: privilegedHandler, Vet: vetLocalRequest}
}

func newPatchRequest(pkgManager, patchType string, packageNames []string, dryRun, aptDisableRetries bool) *privileged.Request {
	kind := privileged.KindNamed
	if patchType == "patch_all" {
		kind = privileged.KindAll
	}
	req := &privileged.Request{
		Op:                privileged.OpPkgPatch,
		Manager:           pkgManager,
		Kind:              kind,
		Packages:          packageNames,
		DryRun:            dryRun,
		AptDisableRetries: aptDisableRetries,
	}
	if useHelper() && kind == privileged.KindAll {
		req.Packages = nil
	}
	return req
}

func patchTypeOf(req *privileged.Request) string {
	if req.Kind == privileged.KindAll {
		return "patch_all"
	}
	return "patch_package"
}

func ownPatchRunner(pkgManager string) bool {
	return pkgManager == "apk" || pkgManager == "zypper"
}

func dnfUpgradeArgs(dryRun, security bool, skip string, packageNames []string) []string {
	args := []string{"upgrade", "-y"}
	if dryRun {
		args = []string{"upgrade", "--assumeno"}
	}
	if security {
		args = append(args, "--security")
	}
	if skip != "" {
		args = append(args, skip)
	}
	// No "--" before the names: dnf5 refuses it.
	return append(args, packageNames...)
}

func agentAccount() (int, int, bool) {
	u, err := user.Lookup(privileged.User)
	if err != nil {
		return 0, 0, false
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return uid, gid, true
}

func checkPrivilege() error {
	if runtime.GOOS == "windows" {
		// On Windows, admin check is done at install time; agent runs as Administrator
		return nil
	}
	euid := os.Geteuid()
	if euid == 0 {
		return nil
	}
	if runtime.GOOS == "linux" {
		if uid, _, ok := agentAccount(); ok && uid == euid {
			return nil
		}
		return fmt.Errorf("this command must run as root or as the %s user, please run with sudo", privileged.User)
	}
	return fmt.Errorf("this command requires root privileges, please run with sudo or as root user")
}

func privilegedHandler(ctx context.Context, req *privileged.Request, grant privileged.Grant, stdout, _ io.Writer) (any, error) {
	switch req.Op {
	case privileged.OpVersion:
		return map[string]string{"version": pkgversion.Version}, nil
	case privileged.OpPkgPatch:
		if m := packages.New(logger, packages.CacheRefreshConfig{}).DetectPackageManager(); m != req.Manager {
			return nil, fmt.Errorf("this host's package manager is %s, not %s", m, req.Manager)
		}
		return nil, patchBesideNoSnapshot(ctx, req.DryRun, func() error { return runPatchSteps(ctx, req, grant, toPatchSink(stdout)) })
	case privileged.OpPkgRefresh:
		return nil, packages.RefreshCache(ctx, req.Manager)
	case privileged.OpAgentUpdate:
		return installStagedAgent(ctx, req.Signature, req.KeyBundle)
	case privileged.OpTrustUpdate:
		return applyKeyBundle(req.KeyBundle)
	case privileged.OpAgentRestart:
		return nil, scheduleAgentRestart()
	case privileged.OpComplianceInstall:
		return nil, compliance.InstallScanner(ctx, logger, req.Scanner)
	case privileged.OpOscapScan:
		return compliance.RunOpenSCAPScan(ctx, logger, &models.ComplianceScanOptions{
			ProfileID:            req.Profile,
			RuleID:               req.Rule,
			EnableRemediation:    req.Remediate,
			FetchRemoteResources: req.FetchRemote,
		})
	case privileged.OpSSGUpdate:
		uid, _, ok := agentAccount()
		if !ok {
			return nil, errors.New("the patchmon user does not exist")
		}
		return nil, compliance.InstallStagedSSG(logger, privileged.SSGStageDir, req.File, req.Version, req.Signature, uid)
	case privileged.OpDockerBench:
		return compliance.RunDockerBench(ctx, logger, req.PullOnly)
	case privileged.OpMachineID:
		return map[string]string{"machine_id": system.New(logger).HostMachineID()}, nil
	case privileged.OpVulnCollect:
		return vulninv.Collect(ctx, vulninv.Options{AgentVersion: pkgversion.Version})
	case privileged.OpGuestList:
		return collectGuestInventory(ctx, grant.PolicyPath)
	case privileged.OpGuestReadProof, privileged.OpGuestCheck, privileged.OpGuestSnapshotCreate, privileged.OpGuestSnapshotStatus, privileged.OpGuestSnapshotDelete:
		return runGuestOperation(ctx, req, grant.PolicyPath)
	case privileged.OpDockerGrant:
		changed, err := harden.GrantDocker(harden.Options{Logger: logger})
		return map[string]bool{"changed": changed}, err
	case privileged.OpDockerRevoke:
		changed, err := harden.RevokeDocker(harden.Options{Logger: logger})
		return map[string]bool{"changed": changed}, err
	case privileged.OpSystemReboot:
		return nil, performReboot(ctx, req.DelaySeconds, grant.PolicyPath)
	}
	return nil, fmt.Errorf("unsupported op %q", req.Op)
}

type helperComplianceOps struct {
	runner privileged.Runner
}

func (h helperComplianceOps) run(ctx context.Context, req *privileged.Request) (json.RawMessage, error) {
	if h.runner != nil {
		return h.runner.Run(ctx, req, nil, nil)
	}
	return privileged.Client{}.Run(ctx, req, nil, nil)
}

func (h helperComplianceOps) Install(ctx context.Context, scanner string) error {
	_, err := h.run(ctx, &privileged.Request{Op: privileged.OpComplianceInstall, Scanner: scanner})
	return err
}

// refreshSSGContent fetches signed content from the server; the helper refuses anything else.
var refreshSSGContent = func() error { return upgradeSSGContentWith("", true) }

func (h helperComplianceOps) OpenSCAPScan(ctx context.Context, o *models.ComplianceScanOptions) (*models.ComplianceScan, error) {
	req := &privileged.Request{
		Op:          privileged.OpOscapScan,
		Profile:     o.ProfileID,
		Rule:        o.RuleID,
		Remediate:   o.EnableRemediation,
		FetchRemote: o.FetchRemoteResources,
	}
	res, err := h.run(ctx, req)
	var remote *privileged.RemoteError
	if errors.As(err, &remote) && remote.Code == privileged.ExitUntrusted && ctx.Err() == nil {
		logger.WithError(err).Warn("SCAP content is not trusted on this host; fetching signed content from the server")
		if rerr := refreshSSGContent(); rerr != nil {
			return nil, fmt.Errorf("%w; fetching signed content failed: %w", err, rerr)
		}
		res, err = h.run(ctx, req)
	}
	if err != nil {
		return nil, err
	}
	return decodeScan(res)
}

func (h helperComplianceOps) InstallSSG(ctx context.Context, file, version, signature string) error {
	_, err := h.run(ctx, &privileged.Request{Op: privileged.OpSSGUpdate, File: file, Version: version, Signature: signature})
	return err
}

func (h helperComplianceOps) DockerBench(ctx context.Context, pullOnly bool) (*models.ComplianceScan, error) {
	res, err := h.run(ctx, &privileged.Request{Op: privileged.OpDockerBench, PullOnly: pullOnly})
	if err != nil || pullOnly {
		return nil, err
	}
	return decodeScan(res)
}

func decodeScan(res json.RawMessage) (*models.ComplianceScan, error) {
	if len(res) == 0 || string(res) == "null" {
		return nil, errors.New("privileged helper returned no scan result")
	}
	var scan models.ComplianceScan
	if err := json.Unmarshal(res, &scan); err != nil {
		return nil, fmt.Errorf("decoding scan result from the privileged helper: %w", err)
	}
	return &scan, nil
}

func helperMachineID() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := privileged.Client{}.Run(ctx, &privileged.Request{Op: privileged.OpMachineID}, nil, nil)
	if err != nil {
		return "", err
	}
	var out struct {
		MachineID string `json:"machine_id"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return "", err
	}
	return out.MachineID, nil
}

func cacheRefreshConfig() packages.CacheRefreshConfig {
	c := packages.CacheRefreshConfig{
		Mode:   cfgManager.GetPackageCacheRefreshMode(),
		MaxAge: cfgManager.GetPackageCacheRefreshMaxAge(),
	}
	if useHelper() {
		c.Refresher = func(ctx context.Context, manager string) error {
			_, err := privileged.Client{}.Run(ctx, &privileged.Request{Op: privileged.OpPkgRefresh, Manager: manager}, nil, nil)
			return err
		}
	} else if _, err := vetLocalRequest(&privileged.Request{Op: privileged.OpPkgRefresh}); err != nil {
		c.Refresher = func(context.Context, string) error { return err }
	}
	return c
}

var unsignedUpdateLogged sync.Map

// signedUpdateOffered reports whether the agent may download the offered update; it
// logs the reason it may not once per offered version.
func signedUpdateOffered(info *ServerVersionInfo) bool {
	reason := ""
	switch {
	case info == nil:
		reason = "the server did not answer the version check"
	case strings.TrimSpace(info.Signature) == "":
		reason = "the server sent no release signature"
	case release.Trusted().Empty():
		reason = "this agent build has no trusted release key"
	}
	if reason == "" {
		return true
	}
	version := "unknown"
	if info != nil {
		version = info.LatestVersion
	}
	if _, seen := unsignedUpdateLogged.LoadOrStore(version+"|"+reason, true); !seen {
		logger.WithField("version", logutil.Sanitize(version)).Warn("Agent update skipped: " + reason + ", and this agent only installs signed updates")
	}
	return false
}

// verifyDownloadedAgent checks the downloaded bytes against the release signature
// before anything is written to disk or executed.
func verifyDownloadedAgent(data []byte, signature string, keys release.Trust, goos, goarch, running string) (release.Signature, error) {
	sig, err := release.Parse([]byte(signature))
	if err != nil {
		return sig, fmt.Errorf("update refused: %w", err)
	}
	if sig.Kind != release.KindAgent {
		return sig, errors.New("update refused: not an agent release signature")
	}
	if sig.OS != goos || sig.Arch != goarch {
		return sig, fmt.Errorf("update refused: the release is signed for %s/%s, this host is %s/%s", sig.OS, sig.Arch, goos, goarch)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != sig.SHA256 {
		return sig, fmt.Errorf("update refused: the downloaded binary's sha256 %s does not match the signed %s", got, sig.SHA256)
	}
	if pkgversion.Compare(sig.Version, running) < 0 {
		return sig, fmt.Errorf("update refused: signed version %s is older than the running %s", sig.Version, running)
	}
	if err := sig.Verify(keys); err != nil {
		return sig, fmt.Errorf("update refused, the release signature was rejected: %w: %w", errKeyNotTrusted, err)
	}
	return sig, nil
}

var errKeyNotTrusted = errors.New("the signing key is not trusted by this agent build")

var bundleRoots = release.RootPublicKeys

// bundleTrust is only a pre-check; the helper decides with its own stored key state.
func bundleTrust(bundle string) release.Trust {
	tr := release.Trusted()
	st, _, err := release.KeyState{}.WithFloor(release.EmbeddedBundle(), bundleRoots())
	if err != nil {
		logger.WithError(err).Warn("The key bundle built into this agent was ignored")
		st = release.KeyState{}
	}
	if bundle == "" {
		return tr.WithRoots(st, bundleRoots())
	}
	b, err := release.ParseBundle([]byte(bundle))
	var root ed25519.PublicKey
	if err == nil {
		root, err = b.SignedBy(bundleRoots())
	}
	var next release.KeyState
	if err == nil {
		next, err = st.Apply(b, root, bundleRoots())
	}
	if errors.Is(err, release.ErrStaleBundle) || errors.Is(err, release.ErrSameBundle) {
		return tr.WithRoots(st, bundleRoots())
	}
	if err != nil {
		logger.WithError(err).Warn("The server's key bundle was ignored")
		return tr.WithRoots(st, bundleRoots())
	}
	return tr.WithRoots(next, bundleRoots())
}

var offeredBundles sync.Map

var bundleWarned sync.Map

// offerKeyBundle records the server's key bundle, through the helper when there is one, until it has been taken.
func offerKeyBundle(bundle string) {
	if bundle == "" {
		return
	}
	offerKeyBundleTo(privRunner(), bundle)
}

func offerKeyBundleTo(runner privileged.Runner, bundle string) {
	b, err := release.ParseBundle([]byte(bundle))
	if err != nil {
		return
	}
	digest := b.Digest()
	if _, done := offeredBundles.Load(digest); done {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := runner.Run(ctx, &privileged.Request{Op: privileged.OpTrustUpdate, KeyBundle: bundle}, nil, nil); err != nil {
		if _, seen := bundleWarned.LoadOrStore(digest, true); !seen {
			logger.WithError(err).WithField("chain", b.Chain).WithField("serial", b.Serial).Warn("The server's key bundle was not recorded; if the error reports an untrusted key state, see the operator guide")
		}
		return
	}
	offeredBundles.Store(digest, true)
}

func updateAgentViaHelper(data []byte, signature, keyBundle string) error {
	sig, err := verifyDownloadedAgent(data, signature, bundleTrust(keyBundle), runtime.GOOS, runtime.GOARCH, pkgversion.Version)
	if errors.Is(err, errKeyNotTrusted) {
		logger.WithError(err).Info("This agent build does not trust the update's signing key; the privileged helper decides with its stored key state")
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(privileged.UpdateDir, 0o700); err != nil {
		return fmt.Errorf("failed to create update directory: %w", err)
	}
	staged := privileged.StagedAgent
	_ = os.Remove(staged)
	f, err := os.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("failed to stage new agent: %w", err)
	}
	defer func() { _ = os.Remove(staged) }()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("failed to stage new agent: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("failed to stage new agent: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := privRunner().Run(ctx, &privileged.Request{Op: privileged.OpAgentUpdate, Signature: signature, KeyBundle: keyBundle}, nil, nil); err != nil {
		return fmt.Errorf("privileged helper did not install the update: %w", err)
	}
	logger.WithField("version", sig.Version).Info("Agent updated successfully")
	markRecentUpdate()
	logger.Info("The privileged helper restarts the service; exiting to allow the new process to start")
	_ = os.Remove(staged)
	os.Exit(0)
	return nil
}

func restartViaHelper(ctx context.Context) {
	if _, err := privRunner().Run(ctx, &privileged.Request{Op: privileged.OpAgentRestart}, nil, nil); err != nil {
		logger.WithError(err).Warn("Privileged helper could not schedule a restart; exiting so the service manager restarts the agent")
	} else {
		logger.Info("Restart scheduled by the privileged helper, exiting now...")
	}
	time.Sleep(500 * time.Millisecond)
	os.Exit(0)
}
