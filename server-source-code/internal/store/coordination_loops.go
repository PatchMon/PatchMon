package store

import (
	"context"
	"slices"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// maxCycleCheckRows bounds the expanded after-rule graph a loop check reads; ListAfterRuleHosts asks for one more.
const maxCycleCheckRows = 200000

// CoordinationCycleError is returned when an after rule would make hosts wait on each other in a loop.
type CoordinationCycleError struct {
	// Cycle alternates rule names and host IDs, starting and ending at the rule being written.
	Cycle []string
}

func (e *CoordinationCycleError) Error() string {
	return "coordination rules would wait on each other: " + strings.Join(e.Cycle, " -> ")
}

type loopNode struct {
	rule bool
	id   string
}

// afterGraph is the enabled after rules expanded to hosts: a member waits on its rule, and a rule waits on its
// predecessors that are not also its members.
type afterGraph struct {
	names    map[string]string
	preds    map[string][]string
	memberOf map[string][]string
}

func loadAfterGraph(ctx context.Context, q *db.Queries) (*afterGraph, error) {
	rows, err := q.ListAfterRuleHosts(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) > maxCycleCheckRows {
		return nil, ErrCoordinationGraphTooLarge
	}
	g := &afterGraph{names: map[string]string{}, preds: map[string][]string{}, memberOf: map[string][]string{}}
	members := map[string]map[string]bool{}
	for _, r := range rows {
		g.names[r.RuleID] = r.Name
		if r.Role == "member" {
			if members[r.RuleID] == nil {
				members[r.RuleID] = map[string]bool{}
			}
			members[r.RuleID][r.HostID] = true
			g.memberOf[r.HostID] = append(g.memberOf[r.HostID], r.RuleID)
		}
	}
	for _, r := range rows {
		if r.Role == "predecessor" && !members[r.RuleID][r.HostID] {
			g.preds[r.RuleID] = append(g.preds[r.RuleID], r.HostID)
		}
	}
	return g, nil
}

func (g *afterGraph) next(n loopNode) []loopNode {
	var out []loopNode
	if n.rule {
		for _, h := range g.preds[n.id] {
			out = append(out, loopNode{id: h})
		}
	} else {
		for _, r := range g.memberOf[n.id] {
			out = append(out, loopNode{rule: true, id: r})
		}
	}
	return out
}

// cycleThrough returns a loop that passes through rule ruleID, or nil.
func (g *afterGraph) cycleThrough(ruleID string) []string {
	if _, ok := g.names[ruleID]; !ok {
		return nil
	}
	start := loopNode{rule: true, id: ruleID}
	parent := map[loopNode]loopNode{start: start}
	queue := []loopNode{start}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		for _, m := range g.next(n) {
			if m == start {
				var path []string
				for c := n; ; c = parent[c] {
					if c.rule {
						path = append(path, g.names[c.id])
					} else {
						path = append(path, c.id)
					}
					if c == start {
						break
					}
				}
				slices.Reverse(path)
				return append(path, g.names[ruleID])
			}
			if _, seen := parent[m]; !seen {
				parent[m] = n
				queue = append(queue, m)
			}
		}
	}
	return nil
}

// loops returns the strongly connected components that contain a loop, as sets of nodes (iterative Tarjan).
func (g *afterGraph) loops() [][]loopNode {
	index := map[loopNode]int{}
	low := map[loopNode]int{}
	onStack := map[loopNode]bool{}
	var stack []loopNode
	var out [][]loopNode
	counter := 0
	type frame struct {
		n    loopNode
		next []loopNode
		i    int
	}
	visit := func(root loopNode) {
		index[root], low[root] = counter, counter
		counter++
		stack = append(stack, root)
		onStack[root] = true
		frames := []frame{{n: root, next: g.next(root)}}
		for len(frames) > 0 {
			f := &frames[len(frames)-1]
			if f.i < len(f.next) {
				m := f.next[f.i]
				f.i++
				if _, seen := index[m]; !seen {
					index[m], low[m] = counter, counter
					counter++
					stack = append(stack, m)
					onStack[m] = true
					frames = append(frames, frame{n: m, next: g.next(m)})
				} else if onStack[m] {
					low[f.n] = min(low[f.n], index[m])
				}
				continue
			}
			n := f.n
			frames = frames[:len(frames)-1]
			if len(frames) > 0 {
				p := frames[len(frames)-1].n
				low[p] = min(low[p], low[n])
			}
			if low[n] == index[n] {
				var comp []loopNode
				for {
					top := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[top] = false
					comp = append(comp, top)
					if top == n {
						break
					}
				}
				if len(comp) > 1 {
					out = append(out, comp)
				}
			}
		}
	}
	ids := make([]string, 0, len(g.names))
	for id := range g.names {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if n := (loopNode{rule: true, id: id}); !seenNode(index, n) {
			visit(n)
		}
	}
	return out
}

func seenNode(index map[loopNode]int, n loopNode) bool {
	_, ok := index[n]
	return ok
}

// checkAfterCycle refuses an enabled after rule that closes a loop. Other rules are never checked here.
func checkAfterCycle(ctx context.Context, q *db.Queries, ruleID string, in CoordinationRuleInput) error {
	if in.Kind != "after" || !in.Enabled {
		return nil
	}
	g, err := loadAfterGraph(ctx, q)
	if err != nil {
		return err
	}
	if c := g.cycleThrough(ruleID); c != nil {
		return &CoordinationCycleError{Cycle: c}
	}
	return nil
}

// CoordinationLoops is which enabled after rules are in a loop, and for each host in one, the rules of its loop.
type CoordinationLoops struct {
	Rules map[string]bool
	Hosts map[string][]string
}

// Loops checks every enabled after rule for loops that memberships made after the rule was saved can close.
// It returns ErrCoordinationGraphTooLarge, and no result, above the same cap as the write-time check.
func (s *CoordinationStore) Loops(ctx context.Context) (*CoordinationLoops, error) {
	q := s.db.DB(ctx).Queries
	has, err := q.HasEnabledAfterRules(ctx)
	if err != nil {
		return nil, err
	}
	out := &CoordinationLoops{Rules: map[string]bool{}, Hosts: map[string][]string{}}
	if !has {
		return out, nil
	}
	g, err := loadAfterGraph(ctx, q)
	if err != nil {
		return nil, err
	}
	for _, comp := range g.loops() {
		var rules []string
		for _, n := range comp {
			if n.rule {
				out.Rules[n.id] = true
				rules = append(rules, g.names[n.id])
			}
		}
		slices.Sort(rules)
		for _, n := range comp {
			if !n.rule {
				out.Hosts[n.id] = rules
			}
		}
	}
	return out, nil
}

// GroupsInAfterRules reports whether any of the groups is a target of an enabled after rule.
func (s *CoordinationStore) GroupsInAfterRules(ctx context.Context, groupIDs []string) (bool, error) {
	if len(groupIDs) == 0 {
		return false, nil
	}
	return s.db.DB(ctx).Queries.GroupsInAfterRules(ctx, groupIDs)
}
