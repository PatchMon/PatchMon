package pve

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"patchmon-agent/internal/hypervisor"
	"patchmon-agent/internal/logutil"
)

// What Proxmox prints about freezing and thawing. A line after the thaw that no pattern knows counts as unclear.
var (
	thawFailedPattern  = regexp.MustCompile(`guest-fsfreeze-thaw problems|fsthaw '`)
	thawSkippedPattern = regexp.MustCompile(`skipping guest file ?system freeze - already frozen`)
	afterThawPattern   = regexp.MustCompile(`^(?:$|"?UPID:|TASK OK$|` +
		`waiting for QEMU to finish the 'savevm-end' command|could not check if 'savevm-end' completed|timeout waiting for 'savevm-end'|` +
		`synced guest clock via guest agent|skipping guest time sync|could not sync guest time after snapshot)`)
)

const (
	freezeLine = "freeze guest filesystem"
	thawLine   = "thaw guest filesystem"

	freezeQuestionTimeout = 8 * time.Second
)

type thawVerdict int

const (
	thawClean thawVerdict = iota
	thawUnclear
	thawFailed
)

// thawOf judges what a snapshot task printed about the thaw, and returns the line it did not like.
func thawOf(output string) (thawVerdict, string) {
	if m := thawFailedPattern.FindStringIndex(output); m != nil {
		line, _, _ := strings.Cut(output[m[0]:], "\n")
		return thawFailed, line
	}
	if thawSkippedPattern.MatchString(output) {
		return thawUnclear, "the file systems were frozen before the snapshot"
	}
	froze, thawed := false, false
	for line := range strings.Lines(output) {
		line = strings.TrimSpace(line)
		switch {
		case line == freezeLine:
			froze = true
		case line == thawLine:
			thawed = true
		case thawed && !afterThawPattern.MatchString(line):
			return thawUnclear, line
		}
	}
	if froze && !thawed {
		return thawUnclear, "no thaw was reported"
	}
	return thawClean, ""
}

type freezeState string

const (
	freezeUnknown freezeState = ""
	stateFrozen   freezeState = "frozen"
	stateThawed   freezeState = "thawed"
)

// freezeState asks a VM's guest agent, or reads a container's control group. A guest that does not answer is unknown.
func (d *Driver) freezeState(ctx context.Context, g *guest) freezeState {
	if g.kind == hypervisor.KindContainer {
		return d.containerFreezeState(g.id)
	}
	if enabled, _, _ := strings.Cut(strings.TrimPrefix(g.conf["agent"], "enabled="), ","); enabled != "1" {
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
func (d *Driver) confirmThawed(ctx context.Context, g *guest, output string) error {
	verdict, line := thawOf(output)
	state := freezeUnknown
	if verdict != thawFailed {
		if state = d.freezeState(ctx, g); state == stateFrozen {
			select {
			case <-ctx.Done():
			case <-time.After(d.poll):
			}
			state = d.freezeState(ctx, g)
		}
	}
	why := ""
	switch {
	case verdict == thawFailed:
		why = "Proxmox could not thaw them"
	case state == stateFrozen:
		why = "they are still frozen"
	case verdict == thawUnclear && state != stateThawed:
		why = "it is not clear whether they were thawed"
	default:
		return nil
	}
	if line != "" {
		why = fmt.Sprintf("%s: %s", why, logutil.Sanitize(line))
	}
	return hypervisorError(hypervisor.CodeGuestFrozen, "the snapshot was taken, but the file systems of guest %s may still be frozen; %s", g.id, why)
}
