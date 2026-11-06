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
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"patchmon-agent/internal/privileged"
)

var elfMagic = []byte{0x7f, 'E', 'L', 'F'}

func installStagedAgent(ctx context.Context, sha string) (any, error) {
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
	cred := &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
	version, err := installAgentBinary(ctx, privileged.StagedAgent, target, sha, cred, uid, 0)
	if err != nil {
		return nil, err
	}
	if err := scheduleRestart(true); err != nil {
		return nil, fmt.Errorf("agent binary replaced but the restart could not be scheduled: %w", err)
	}
	return map[string]string{"version": version}, nil
}

func installAgentBinary(ctx context.Context, staged, target, sha string, cred *syscall.Credential, ownerUIDs ...int) (string, error) {
	f, err := os.OpenFile(staged, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", fmt.Errorf("opening the staged agent binary: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("the staged agent binary is not a regular file")
	}
	if info.Size() > privileged.MaxStagedBytes {
		return "", fmt.Errorf("the staged agent binary is larger than %d bytes", privileged.MaxStagedBytes)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !slices.Contains(ownerUIDs, int(st.Uid)) {
		return "", errors.New("the staged agent binary is not owned by the agent user")
	}

	tmp, err := os.CreateTemp(filepath.Dir(target), ".patchmon-agent.new-*")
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
		if got := hex.EncodeToString(h.Sum(nil)); got != sha {
			err = fmt.Errorf("binary hash mismatch: expected %s, got %s", sha, got)
		}
	}
	if err == nil {
		magic := make([]byte, len(elfMagic))
		if _, rerr := tmp.ReadAt(magic, 0); rerr != nil || !bytes.Equal(magic, elfMagic) {
			err = errors.New("the staged agent binary is not an ELF executable")
		}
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
	if cred != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("the new agent binary does not run: %w", err)
	}
	version := ""
	if m := agentVersionOutputRe.FindStringSubmatch(string(out)); len(m) >= 2 {
		version = m[1]
	}

	cleanupOldBackups(target)
	backupPath := fmt.Sprintf("%s.backup.%s", target, time.Now().Format("20060102_150405"))
	if err := copyFile(target, backupPath); err != nil {
		return "", fmt.Errorf("failed to create backup: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return "", fmt.Errorf("failed to replace executable: %w", err)
	}
	logger.WithField("version", version).Info("helper: agent binary replaced")
	return version, nil
}

var agentRestartDelay = 2 * time.Second

func scheduleAgentRestart() error {
	return scheduleRestart(false)
}

// After an update the helper restarts too, or a long-lived OpenRC helper keeps running the old binary.
func scheduleRestart(withHelper bool) error {
	var name string
	var args []string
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
		return errors.New("no systemd or OpenRC found to restart the agent")
	}
	time.AfterFunc(agentRestartDelay, func() {
		cmd := exec.Command(name, args...)
		cmd.SysProcAttr = sysProcAttrForDetach()
		if err := cmd.Start(); err != nil {
			logger.WithError(err).Error("helper: failed to restart the agent service")
			return
		}
		go func() { _ = cmd.Wait() }()
	})
	return nil
}
