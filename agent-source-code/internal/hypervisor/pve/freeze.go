package pve

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"patchmon-agent/internal/hypervisor"
	"patchmon-agent/internal/logutil"
)

// What Proxmox prints about freezing and thawing. Before libpve-guest-common-perl 6.0.3 there is no freezeLine, and before
// qemu-server 9.1.6 a thaw that the guest agent refuses leaves no trace at all.
var (
	freezeRefusedPattern = regexp.MustCompile(`(?m)^unable to freeze guest fs - `)
	thawFailedPattern    = regexp.MustCompile(`guest-fsfreeze-thaw problems|fsthaw '`)
	notFrozenPattern     = regexp.MustCompile(`skipping guest file ?system freeze - (?:disabled|agent configured)|QEMU Guest Agent is not running`)
	freezePattern        = regexp.MustCompile(`(?m)^` + freezeLine + `\s*$`)
)

const (
	freezeLine = "freeze guest filesystem"

	freezeQuestionTimeout = 8 * time.Second
	thawPatience          = 60 * time.Second
)

type thawProof int

const (
	proofNotNeeded thawProof = iota
	proofNotFrozen
	proofThawed
	proofImpossible
)

// neededProof says what has to be known about the guest before a snapshot task that printed output counts as good.
func neededProof(output string, canFreeze bool) (thawProof, string) {
	froze := freezePattern.MatchString(output)
	switch {
	case froze && freezeRefusedPattern.MatchString(output):
		return proofNotFrozen, ""
	case thawFailedPattern.MatchString(output):
		line, _, _ := strings.Cut(output[thawFailedPattern.FindStringIndex(output)[0]:], "\n")
		return proofImpossible, line
	case !froze && (!canFreeze || notFrozenPattern.MatchString(output)):
		return proofNotNeeded, ""
	}
	return proofThawed, ""
}

type freezeState string

const (
	freezeUnknown freezeState = ""
	stateFrozen   freezeState = "frozen"
	stateThawed   freezeState = "thawed"
)

// agentFreezeState asks a VM's guest agent. One that does not answer is unknown.
func (d *Driver) agentFreezeState(ctx context.Context, g *guest) freezeState {
	if g.conf.agentOff() {
		return freezeUnknown
	}
	ctx, cancel := context.WithTimeout(ctx, freezeQuestionTimeout)
	defer cancel()
	var answer struct {
		Result any `json:"result"`
	}
	if err := d.pvesh(ctx, "create", &answer, g.path+"/agent/fsfreeze-status"); err != nil {
		return freezeUnknown
	}
	switch s, _ := answer.Result.(string); freezeState(s) {
	case stateFrozen:
		return stateFrozen
	case stateThawed:
		return stateThawed
	}
	return freezeUnknown
}

func (d *Driver) containerFreezeState(id string) freezeState {
	state := freezeUnknown
	for _, group := range []string{id, filepath.Join(id, "ns")} {
		f, err := os.Open(filepath.Join(d.cgroups, "lxc", group, "cgroup.events"))
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(f, 4096))
		_ = f.Close()
		for line := range strings.Lines(string(data)) {
			switch strings.TrimSpace(line) {
			case "frozen 1":
				return stateFrozen
			case "frozen 0":
				state = stateThawed
			}
		}
	}
	return state
}

// confirmThawed fails unless the guest can write again after the task that printed output.
func (d *Driver) confirmThawed(ctx context.Context, g *guest, output string, canFreeze bool) error {
	failed := func(why string) error {
		return hypervisorError(hypervisor.CodeGuestFrozen, "after the snapshot task, the file systems of guest %s may still be frozen: %s", g.id, why)
	}
	proof, line := neededProof(output, canFreeze)
	switch proof {
	case proofNotNeeded:
		return nil
	case proofImpossible:
		return failed("Proxmox could not thaw them: " + logutil.Sanitize(line))
	}
	ctx, cancel := context.WithTimeout(ctx, d.thawPatience)
	defer cancel()
	for {
		live, err := d.liveState(ctx, g)
		if err == nil && (live.freeze == stateThawed || live.freeze == freezeUnknown && proof == proofNotFrozen) {
			return nil
		}
		select {
		case <-ctx.Done():
			if live.freeze == stateFrozen {
				return failed("they are reported as frozen")
			}
			return failed("nothing confirmed that they were thawed")
		case <-time.After(d.poll):
		}
	}
}
