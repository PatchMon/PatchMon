//go:build darwin

package mscp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"patchmon-agent/internal/procgroup"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

func TestStopKillsRunningCheckAndRefusesNew(t *testing.T) {
	prev := groups
	groups = procgroup.NewTracker()
	t.Cleanup(func() { groups = prev })

	pidFile := filepath.Join(t.TempDir(), "pid")
	done := make(chan error, 1)
	go func() {
		_, _, err := zshExecutor(context.Background(), "sleep 60 & echo $! > "+pidFile+"; wait", []string{"PATH=/usr/bin:/bin"})
		done <- err
	}()
	var child int
	deadline := time.Now().Add(5 * time.Second)
	for {
		if b, err := os.ReadFile(pidFile); err == nil && strings.HasSuffix(string(b), "\n") {
			if child, err = strconv.Atoi(strings.TrimSpace(string(b))); err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("check never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })

	groups.Stop(500 * time.Millisecond)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a stopped check reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not end the running check")
	}
	deadline = time.Now().Add(3 * time.Second)
	for !errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d outlived its group", child)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, code, err := zshExecutor(context.Background(), "exit 0", nil); err == nil || code != -1 {
		t.Fatalf("a check started after Stop ran: code=%d err=%v", code, err)
	}
	if groups.Len() != 0 {
		t.Fatalf("%d entries left, want 0", groups.Len())
	}
}

func TestRunProducesNoScanWhenStoppedMidRun(t *testing.T) {
	prev := groups
	groups = procgroup.NewTracker()
	t.Cleanup(func() { groups = prev })

	b := &Bundle{OSMajor: 26, Baselines: []Baseline{{ID: "cis_lvl1"}}}
	for i := range 20 {
		id := fmt.Sprintf("slow_%d", i)
		b.Baselines[0].Rules = append(b.Baselines[0].Rules, id)
		b.Rules = append(b.Rules, Rule{ID: id, Check: "sleep 60", ResultType: ResultString, Expected: "x"})
	}
	s := newScanner(logrus.New(), b, Host{OSMajor: 26}, zshExecutor)
	s.ruleTimeout = time.Minute
	s.summaryPath = filepath.Join(t.TempDir(), "summary.json")

	type result struct {
		scan *models.ComplianceScan
		err  error
	}
	done := make(chan result, 1)
	go func() {
		scan, err := s.Run(context.Background(), "cis_lvl1")
		done <- result{scan, err}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for groups.Len() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no rule started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	groups.Stop(500 * time.Millisecond)

	select {
	case r := <-done:
		if !errors.Is(r.err, procgroup.ErrStopping) {
			t.Fatalf("Run returned %v, want ErrStopping", r.err)
		}
		if r.scan != nil {
			t.Fatal("Run returned a scan after the agent began stopping")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run kept going after Stop")
	}
	if _, err := os.Stat(s.summaryPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("summary written for an abandoned scan: %v", err)
	}
}
