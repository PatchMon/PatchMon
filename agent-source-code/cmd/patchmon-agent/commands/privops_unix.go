//go:build !windows

package commands

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"patchmon-agent/internal/keystore"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/release"
)

func installStagedAgent(ctx context.Context, signature, keyBundle string) (any, error) {
	if keyBundle != "" {
		if _, err := applyKeyBundle(keyBundle); errors.Is(err, keystore.ErrNewerState) {
			logger.WithError(err).Warn("helper: recorded revocations only from the key bundle sent with the update")
		} else if err != nil {
			logger.WithError(err).Warn("helper: the key bundle sent with the update was not applied")
		}
	}
	keys, err := helperKeyStore().Trusted()
	if err != nil {
		return nil, fmt.Errorf("update refused: %w", err)
	}
	target, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		target = resolved
	}
	uid, gid, ok := agentAccount()
	if !ok {
		return nil, errors.New("the patchmon user does not exist")
	}
	name, args, err := restartCommand(true)
	if err != nil {
		return nil, fmt.Errorf("update refused: %w", err)
	}
	version, err := agentInstall{
		stagedDir:  privileged.UpdateDir,
		stagedName: filepath.Base(privileged.StagedAgent),
		target:     target,
		signature:  []byte(signature),
		keys:       keys,
		running:    pkgversion.Version,
		goos:       runtime.GOOS,
		goarch:     runtime.GOARCH,
		cred:       &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)},
		ownerUID:   uid,
	}.run(ctx)
	if err != nil {
		return nil, err
	}
	runRestartLater(name, args)
	return map[string]string{"version": version}, nil
}

type agentInstall struct {
	stagedDir, stagedName, target string
	signature                     []byte
	keys                          release.Trust
	running, goos, goarch         string
	cred                          *syscall.Credential
	ownerUID                      int
}

// run trusts only a release signature: the hash, version and target all come from it.
func (a agentInstall) run(ctx context.Context) (string, error) {
	sig, err := release.Parse(a.signature)
	if err != nil {
		return "", fmt.Errorf("update refused: %w", err)
	}
	if sig.Kind != release.KindAgent {
		return "", errors.New("update refused: not an agent release signature")
	}
	if err := sig.Verify(a.keys); err != nil {
		return "", fmt.Errorf("update refused: %w", err)
	}
	if sig.OS != a.goos || sig.Arch != a.goarch {
		return "", fmt.Errorf("update refused: the release is signed for %s/%s, this host is %s/%s", sig.OS, sig.Arch, a.goos, a.goarch)
	}
	if pkgversion.Compare(sig.Version, a.running) < 0 {
		return "", fmt.Errorf("update refused: signed version %s is older than the running %s", sig.Version, a.running)
	}

	f, err := privileged.OpenStaged(a.stagedDir, a.stagedName, a.ownerUID)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(a.target), ".patchmon-agent.new-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(f, privileged.MaxStagedBytes+1))
	if err == nil && n > privileged.MaxStagedBytes {
		err = fmt.Errorf("the staged agent binary is larger than %d bytes", privileged.MaxStagedBytes)
	}
	if err == nil {
		if got := hex.EncodeToString(h.Sum(nil)); got != sig.SHA256 {
			err = fmt.Errorf("update refused: the staged binary's sha256 %s does not match the signed %s", got, sig.SHA256)
		}
	}
	if err == nil {
		err = sameExecutableFormat(tmp, a.target)
	}
	if err == nil {
		err = tmp.Chmod(0o755)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}

	vctx, cancel := context.WithTimeout(ctx, versionCheckTimeout)
	defer cancel()
	cmd := exec.CommandContext(vctx, tmpName, "--version")
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	cmd.Dir = "/"
	if a.cred != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: a.cred}
	}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("the new agent binary does not run: %w", err)
	}
	reported := ""
	if m := agentVersionOutputRe.FindStringSubmatch(string(out)); len(m) >= 2 {
		reported = m[1]
	}
	if reported != sig.Version {
		return "", fmt.Errorf("update refused: the binary reports version %q but is signed as %s", reported, sig.Version)
	}

	cleanupOldBackups(a.target)
	backupPath := fmt.Sprintf("%s.backup.%s", a.target, time.Now().Format("20060102_150405"))
	if err := copyFile(a.target, backupPath); err != nil {
		return "", fmt.Errorf("failed to create backup: %w", err)
	}
	if err := os.Rename(tmpName, a.target); err != nil {
		return "", fmt.Errorf("failed to replace executable: %w", err)
	}
	logger.WithField("version", sig.Version).Info("helper: agent binary replaced")
	return sig.Version, nil
}

func sameExecutableFormat(newBin *os.File, current string) error {
	want := make([]byte, 4)
	cur, err := os.Open(current)
	if err != nil {
		return err
	}
	_, rerr := io.ReadFull(cur, want)
	_ = cur.Close()
	got := make([]byte, 4)
	if _, err := newBin.ReadAt(got, 0); err != nil || rerr != nil || !bytes.Equal(got, want) {
		return errors.New("update refused: the staged binary is not an executable for this platform")
	}
	return nil
}

var agentRestartDelay = 2 * time.Second

func scheduleAgentRestart() error {
	name, args, err := restartCommand(false)
	if err != nil {
		return err
	}
	runRestartLater(name, args)
	return nil
}

// After an update the helper restarts too, or a long-lived OpenRC helper keeps running the old binary.
func restartCommand(withHelper bool) (name string, args []string, err error) {
	if info, err := os.Stat("/run/systemd/system"); err == nil && info.IsDir() {
		name, args = "systemctl", []string{"--no-block", "restart", privileged.AgentService + ".service"}
		if withHelper {
			args = append(args, privileged.HelperService+".service")
		}
	} else if _, err := exec.LookPath("rc-service"); err == nil {
		name, args = "rc-service", []string{privileged.AgentService, "restart"}
		if withHelper {
			name, args = "/bin/sh", []string{"-c", "rc-service " + privileged.HelperService + " restart; rc-service " + privileged.AgentService + " restart"}
		}
	} else {
		return "", nil, errors.New("no systemd or OpenRC found to restart the agent")
	}
	return name, args, nil
}

func runRestartLater(name string, args []string) {
	time.AfterFunc(agentRestartDelay, func() {
		cmd := exec.Command(name, args...)
		cmd.SysProcAttr = sysProcAttrForDetach()
		if err := cmd.Start(); err != nil {
			logger.WithError(err).Error("helper: failed to restart the agent service")
			return
		}
		go func() { _ = cmd.Wait() }()
	})
}

var helperKeyStore = keystore.Default

func applyKeyBundle(bundle string) (any, error) {
	chain, serial, changed, err := helperKeyStore().Apply([]byte(bundle))
	if errors.Is(err, release.ErrStaleBundle) {
		return map[string]any{"chain": chain, "serial": serial, "changed": false, "stale": true}, nil
	}
	if errors.Is(err, keystore.ErrNewerState) {
		return nil, fmt.Errorf("key bundle only partly recorded (changed=%v): %w", changed, err)
	}
	if err != nil {
		return nil, fmt.Errorf("key bundle refused: %w", err)
	}
	if changed {
		logger.WithField("chain", chain).WithField("serial", serial).Info("helper: accepted a new key bundle")
	}
	return map[string]any{"chain": chain, "serial": serial, "changed": changed}, nil
}

// pollRevocationURL fetches at most once per interval across helper restarts; the systemd helper exits when idle.
func pollRevocationURL(ctx context.Context, client *http.Client, url string, every time.Duration) {
	store := helperKeyStore()
	var tried time.Time
	for {
		last := store.LastFetch()
		if last.After(time.Now()) {
			last = time.Time{}
		}
		if tried.After(last) {
			last = tried
		}
		if wait := time.Until(last.Add(every)); wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
		if data, err := keystore.Fetch(ctx, client, url); err != nil {
			logger.WithError(err).Warn("helper: could not fetch the key bundle from revocation_url")
		} else if _, err := applyKeyBundle(string(data)); errors.Is(err, keystore.ErrNewerState) {
			logger.WithError(err).Warn("helper: recorded revocations only from the key bundle from revocation_url")
		} else if err != nil {
			logger.WithError(err).Warn("helper: the key bundle from revocation_url was refused")
		}
		if ctx.Err() != nil {
			return
		}
		tried = time.Now()
		if err := store.MarkFetched(tried); err != nil {
			logger.WithError(err).Warn("helper: could not record the revocation_url fetch time")
		}
	}
}

const revocationPollInterval = 6 * time.Hour

func startKeyState(ctx context.Context) {
	if st, skipped, err := helperKeyStore().LoadReport(); err != nil {
		logger.WithError(err).Error("helper: the key state cannot be trusted; updates and SCAP content installs are refused until it is fixed")
	} else {
		if skipped != nil {
			logger.WithField("reason", logutil.Sanitize(skipped.Error())).Warn("helper: the key bundle built into this agent was not fully applied")
		}
		logger.WithField("serials", st.Chains).WithField("revoked", len(st.Revoked)).WithField("endorsed", len(st.Endorsed)).Info("helper: key state")
	}
	if helperKeyStore().WrittenByNewerRelease() {
		logger.Warn("helper: " + keystore.ErrNewerState.Error())
	}
	pol, _ := privileged.LoadPolicy(privileged.PolicyPath)
	if pol.RevocationURL != "" {
		logger.WithField("url", logutil.Sanitize(pol.RevocationURL)).Info("helper: polling revocation_url for key bundles")
		go pollRevocationURL(ctx, &http.Client{Timeout: 30 * time.Second}, pol.RevocationURL, revocationPollInterval)
	}
}
