package vuln

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// The sources of the components of PatchMon's own agent: of a build without a newer one, and of one that an update replaces.
const (
	sourceAgent       = "agent"
	sourceAgentUpdate = "agent_update"
)

const agentBuildsTTL = 10 * time.Minute

var agentPaths = []string{"/usr/local/bin/patchmon-agent", "/usr/local/libexec/patchmon/patchmon-agent"}

// agentBuilds are the agent builds this server offers: the version of each by its SHA-256.
type agentBuilds struct {
	versions map[string]string
	newest   string
}

var knownBuilds struct {
	sync.Mutex
	agentBuilds
	readAt time.Time
}

// readAgentBuilds hashes the agents that the server offers for the systems whose running programs are checked.
func readAgentBuilds(ctx context.Context) agentBuilds {
	knownBuilds.Lock()
	defer knownBuilds.Unlock()
	if len(knownBuilds.versions) > 0 && time.Since(knownBuilds.readAt) < agentBuildsTTL {
		return knownBuilds.agentBuilds
	}
	b := agentBuilds{versions: map[string]string{}}
	for _, arch := range util.SupportedAgentArches("linux") {
		name, _ := util.AgentBinaryName("linux", arch)
		path, err := util.SafePathUnderBase(util.GetAgentsDir(), name)
		if err != nil {
			continue
		}
		info, err := util.GetAgentBinaryInfo(ctx, path)
		if err != nil {
			continue
		}
		b.versions[info.Hash] = info.Version
		if info.Version != "" && (b.newest == "" || util.CompareVersions(info.Version, b.newest) > 0) {
			b.newest = info.Version
		}
	}
	knownBuilds.agentBuilds, knownBuilds.readAt = b, time.Now()
	return b
}

func (b agentBuilds) known(u Unmanaged) bool {
	_, ok := b.versions[strings.ToLower(u.SHA256)]
	return ok && u.SHA256 != ""
}

func (b agentBuilds) older(version string) bool {
	return version != "" && b.newest != "" && util.CompareVersions(version, b.newest) < 0
}

// source is what the components of u count as.
func (b agentBuilds) source(u Unmanaged, reported string) string {
	switch {
	case b.known(u) && !b.older(b.versions[strings.ToLower(u.SHA256)]):
		return sourceAgent
	case b.known(u) || slices.Contains(agentPaths, u.Path) && u.Kind != "container" && b.older(reported):
		return sourceAgentUpdate
	}
	return "unmanaged"
}

// mark tells the components of PatchMon's own agent from those of other programs.
func (b agentBuilds) mark(inv *Inventory, rows []vulnRow) {
	sources := map[string]string{}
	for _, u := range inv.Unmanaged {
		s := b.source(u, inv.AgentVersion)
		if before, ok := sources[u.Path]; ok && before != s {
			s = "unmanaged"
		}
		sources[u.Path] = s
	}
	for i := range rows {
		r := &rows[i]
		switch r.Source {
		case "unmanaged", sourceAgent, sourceAgentUpdate:
			if s := sources[r.SourcePkg]; s != "" {
				r.Source = s
			}
		}
	}
}

func unknownAgentTitle(path string) string {
	return path + " is not a PatchMon agent build this server knows"
}

// review drops the findings about agent builds the server knows. Where another program runs from the path of the agent, it says so.
func (b agentBuilds) review(inv *Inventory, findings []finding) []finding {
	unknown := map[string]bool{}
	for _, u := range inv.Unmanaged {
		if u.Kind != "container" && !b.known(u) {
			unknown[u.Path] = true
		}
	}
	out := findings[:0]
	for _, f := range findings {
		if f.Kind == "unmanaged" {
			if !unknown[f.Ref] {
				continue
			}
			if slices.Contains(agentPaths, f.Ref) {
				f.Title = unknownAgentTitle(f.Ref)
				if b.older(inv.AgentVersion) {
					f.Severity = "low"
					f.Detail = fmt.Sprintf("The agent on this host reports version %s and this server offers %s. Update the agent. If this stays afterwards, check where the program came from.", inv.AgentVersion, b.newest)
				} else {
					f.Severity = "medium"
					f.Detail = "It runs from the path of the PatchMon agent, but its SHA-256 matches none of the agents this server offers. Check where it came from, and reinstall the agent if you did not build it yourself."
				}
			}
		}
		out = append(out, f)
	}
	return out
}

// others leaves out the agent builds the server knows.
func (b agentBuilds) others(programs []Unmanaged) []Unmanaged {
	return slices.DeleteFunc(slices.Clone(programs), b.known)
}
