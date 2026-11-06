package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"runtime"
	"strconv"
	"strings"
	"time"

	"patchmon-agent/internal/harden"
	"patchmon-agent/internal/integrations/compliance"
	"patchmon-agent/internal/packages"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/privileged"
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
	return privileged.Local{Handler: privilegedHandler}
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

func dnfUpgradeArgs(dryRun, security bool, packageNames []string) []string {
	args := []string{"upgrade", "-y"}
	if dryRun {
		args = []string{"upgrade", "--assumeno"}
	}
	if security {
		args = append(args, "--security")
	}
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
		return nil, runPatchSteps(ctx, req, grant, toPatchSink(stdout))
	case privileged.OpPkgRefresh:
		return nil, packages.RefreshCache(ctx, req.Manager)
	case privileged.OpAgentUpdate:
		return installStagedAgent(ctx, req.Signature)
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
		return nil, compliance.InstallStagedSSG(logger, privileged.SSGStageDir, req.File, req.Version, uid)
	case privileged.OpDockerBench:
		return compliance.RunDockerBench(ctx, logger, req.PullOnly)
	case privileged.OpMachineID:
		return map[string]string{"machine_id": system.New(logger).HostMachineID()}, nil
	case privileged.OpDockerGrant:
		changed, err := harden.GrantDocker(harden.Options{Logger: logger})
		return map[string]bool{"changed": changed}, err
	}
	return nil, fmt.Errorf("unsupported op %q", req.Op)
}

type helperComplianceOps struct{}

func (helperComplianceOps) run(ctx context.Context, req *privileged.Request) (json.RawMessage, error) {
	return privileged.Client{}.Run(ctx, req, nil, nil)
}

func (h helperComplianceOps) Install(ctx context.Context, scanner string) error {
	_, err := h.run(ctx, &privileged.Request{Op: privileged.OpComplianceInstall, Scanner: scanner})
	return err
}

func (h helperComplianceOps) OpenSCAPScan(ctx context.Context, o *models.ComplianceScanOptions) (*models.ComplianceScan, error) {
	res, err := h.run(ctx, &privileged.Request{
		Op:          privileged.OpOscapScan,
		Profile:     o.ProfileID,
		Rule:        o.RuleID,
		Remediate:   o.EnableRemediation,
		FetchRemote: o.FetchRemoteResources,
	})
	if err != nil {
		return nil, err
	}
	return decodeScan(res)
}

func (h helperComplianceOps) InstallSSG(ctx context.Context, file, version string) error {
	_, err := h.run(ctx, &privileged.Request{Op: privileged.OpSSGUpdate, File: file, Version: version})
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
	}
	return c
}

func updateAgentViaHelper(data []byte, signature, newVersion string) error {
	if strings.TrimSpace(signature) == "" {
		return errors.New("update refused: the server did not send a release signature for this binary, and this agent only installs signed updates")
	}
	if err := os.MkdirAll(privileged.UpdateDir, 0o700); err != nil {
		return fmt.Errorf("failed to create update directory: %w", err)
	}
	staged := privileged.StagedAgent
	_ = os.Remove(staged)
	f, err := os.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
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
	newVersion, err = validateNewAgent(staged, newVersion)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := privRunner().Run(ctx, &privileged.Request{Op: privileged.OpAgentUpdate, Signature: signature}, nil, nil); err != nil {
		return fmt.Errorf("privileged helper did not install the update: %w", err)
	}
	logger.WithField("version", newVersion).Info("Agent updated successfully")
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
