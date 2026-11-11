//go:build !windows

package commands

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var errKillUserRoot = errors.New("refusing: only root may stop another user's processes, and never uid 0's")

var killUserChild = func() (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return exec.Command(exe, killUserCmdName, "--as-target"), nil
}

// killUserProcesses runs kill(-1, SIGKILL) as uid until none of its processes is left: unlike a
// list of PIDs, a signal sent to -1 by the user itself reaches a process that forks and exits.
func killUserProcesses(uid uint32) error {
	if os.Geteuid() != 0 || uid == 0 {
		return errKillUserRoot
	}
	gid := uid
	if u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10)); err == nil {
		if g, err := strconv.ParseUint(u.Gid, 10, 32); err == nil && g != 0 {
			gid = uint32(g)
		}
	}
	for i := 0; i < 50; i++ {
		cmd, err := killUserChild()
		if err != nil {
			return err
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: gid, Groups: []uint32{}}}
		cmd.Env = append(cmd.Env, "PATH=/usr/sbin:/usr/bin:/sbin:/bin")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("stopping the processes of uid %d: %w: %s", uid, err, strings.TrimSpace(string(out)))
		}
		left, known := processesOf(uid)
		if known && left == 0 || !known && i >= 2 {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("processes of uid %d are still running", uid)
}

func killAllAsSelf() error {
	if os.Geteuid() == 0 || os.Getuid() == 0 {
		return errKillUserRoot
	}
	if err := syscall.Kill(-1, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// processesOf counts processes whose real or saved uid is uid: exactly the ones kill(-1) sent as uid reaches.
func processesOf(uid uint32) (int, bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, false
	}
	want := strconv.FormatUint(uint64(uid), 10)
	n, seen := 0, false
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		f, err := os.Open("/proc/" + e.Name() + "/status")
		if err != nil {
			continue
		}
		seen = true
		s := bufio.NewScanner(f)
		for s.Scan() {
			if fields := strings.Fields(s.Text()); len(fields) > 3 && fields[0] == "Uid:" {
				if fields[1] == want || fields[3] == want {
					n++
				}
				break
			}
		}
		_ = f.Close()
	}
	return n, seen
}
