package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// maxCycleCheckRows bounds the expanded after-rule graph a loop check reads; the queries ask for one more.
const maxCycleCheckRows = 200000

// CycleCheckWait is how long a rule write waits for a graph slot before giving up.
var CycleCheckWait = 5 * time.Second

// ErrCoordinationCheckBusy is returned when a rule write could not get a graph slot within CycleCheckWait.
var ErrCoordinationCheckBusy = errors.New("too many coordination loop checks are running")

// graphSlots bounds how many after-rule graphs this process holds at once, across every context.
var graphSlots = make(chan struct{}, 2)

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
	rules    map[string]bool
	preds    map[string][]string
	memberOf map[string][]string
}

// withGraph loads the graph under a process-wide slot and runs fn; wait 0 waits for as long as ctx allows.
func withGraph(ctx context.Context, q *db.Queries, wait time.Duration, fn func(*afterGraph) error) error {
	acquire := ctx
	if wait > 0 {
		var cancel context.CancelFunc
		acquire, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	select {
	case graphSlots <- struct{}{}:
	case <-acquire.Done():
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrCoordinationCheckBusy
	}
	defer func() { <-graphSlots }()
	n, err := q.CountAfterRuleHosts(ctx)
	if err != nil {
		return err
	}
	if n > maxCycleCheckRows {
		return ErrCoordinationGraphTooLarge
	}
	rows, err := q.ListAfterRuleHosts(ctx)
	if err != nil {
		return err
	}
	if len(rows) > maxCycleCheckRows {
		return ErrCoordinationGraphTooLarge
	}
	g := &afterGraph{rules: map[string]bool{}, preds: map[string][]string{}, memberOf: map[string][]string{}}
	members := map[string]map[string]bool{}
	for _, r := range rows {
		g.rules[r.RuleID] = true
		if r.Role == "member" {
			if members[r.RuleID] == nil {
				members[r.RuleID] = map[string]bool{}
			}
			if !members[r.RuleID][r.HostID] {
				members[r.RuleID][r.HostID] = true
				g.memberOf[r.HostID] = append(g.memberOf[r.HostID], r.RuleID)
			}
		}
	}
	seen := map[[2]string]bool{}
	for _, r := range rows {
		k := [2]string{r.RuleID, r.HostID}
		if r.Role == "predecessor" && !members[r.RuleID][r.HostID] && !seen[k] {
			seen[k] = true
			g.preds[r.RuleID] = append(g.preds[r.RuleID], r.HostID)
		}
	}
	return fn(g)
}

func ruleNames(ctx context.Context, q *db.Queries, ids []string) (map[string]string, error) {
	rows, err := q.ListCoordinationRuleNames(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out, nil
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

// cycleThrough returns a loop that passes through rule ruleID, starting and ending at it, or nil.
func (g *afterGraph) cycleThrough(ruleID string) []loopNode {
	if !g.rules[ruleID] {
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
				var path []loopNode
				for c := n; ; c = parent[c] {
					path = append(path, c)
					if c == start {
						break
					}
				}
				slices.Reverse(path)
				return append(path, start)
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
	ids := make([]string, 0, len(g.rules))
	for id := range g.rules {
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

// checkAfterCycle refuses an enabled after rule that closes a loop. Other rules never load the graph.
func checkAfterCycle(ctx context.Context, q *db.Queries, ruleID string, in CoordinationRuleInput) error {
	if in.Kind != "after" || !in.Enabled {
		return nil
	}
	var cycle []loopNode
	if err := withGraph(ctx, q, CycleCheckWait, func(g *afterGraph) error {
		cycle = g.cycleThrough(ruleID)
		return nil
	}); err != nil || cycle == nil {
		return err
	}
	var ids []string
	for _, n := range cycle {
		if n.rule {
			ids = append(ids, n.id)
		}
	}
	names, err := ruleNames(ctx, q, ids)
	if err != nil {
		return err
	}
	out := make([]string, len(cycle))
	for i, n := range cycle {
		out[i] = n.id
		if n.rule {
			out[i] = names[n.id]
		}
	}
	return &CoordinationCycleError{Cycle: out}
}

// LoopChange is what a recompute of the loop warnings found new: rules that went into a loop, and the hosts
// in those loops.
type LoopChange struct {
	Rules []string
	Hosts []string
}

// RecomputeLoopWarnings rewrites coordination_rules.cycle_warning for the context: true or false for enabled
// after rules, NULL for the rest, and NULL for every rule when the graph is too large to check. It waits for a
// graph slot as long as ctx allows.
func (s *CoordinationStore) RecomputeLoopWarnings(ctx context.Context) (*LoopChange, error) {
	q := s.db.DB(ctx).Queries
	before, err := q.ListLoopWarnedRules(ctx)
	if err != nil {
		return nil, err
	}
	was := map[string]bool{}
	for _, id := range before {
		was[id] = true
	}
	var looped []string
	newHosts := map[string]bool{}
	var newRules []string
	checked := true
	has, err := q.HasEnabledAfterRules(ctx)
	if err != nil {
		return nil, err
	}
	if has {
		err = withGraph(ctx, q, 0, func(g *afterGraph) error {
			for _, comp := range g.loops() {
				fresh := false
				for _, n := range comp {
					if n.rule {
						looped = append(looped, n.id)
						if !was[n.id] {
							fresh = true
							newRules = append(newRules, n.id)
						}
					}
				}
				if fresh {
					for _, n := range comp {
						if !n.rule {
							newHosts[n.id] = true
						}
					}
				}
			}
			return nil
		})
		if errors.Is(err, ErrCoordinationGraphTooLarge) {
			checked, err, looped, newRules = false, nil, nil, nil
			clear(newHosts)
		}
		if err != nil {
			return nil, err
		}
	}
	if looped == nil {
		looped = []string{}
	}
	if err := q.SetCoordinationLoopWarnings(ctx, db.SetCoordinationLoopWarningsParams{Checked: checked, Looped: looped}); err != nil {
		return nil, err
	}
	if len(newRules) == 0 {
		return &LoopChange{}, nil
	}
	names, err := ruleNames(ctx, q, newRules)
	if err != nil {
		return nil, err
	}
	out := &LoopChange{}
	for _, id := range newRules {
		out.Rules = append(out.Rules, names[id])
	}
	for h := range newHosts {
		out.Hosts = append(out.Hosts, h)
	}
	slices.Sort(out.Rules)
	slices.Sort(out.Hosts)
	return out, nil
}

// GroupsInAfterRules reports whether any of the groups is a target of an enabled after rule.
func (s *CoordinationStore) GroupsInAfterRules(ctx context.Context, groupIDs []string) (bool, error) {
	if len(groupIDs) == 0 {
		return false, nil
	}
	return s.db.DB(ctx).Queries.GroupsInAfterRules(ctx, groupIDs)
}

// HostsInAfterRules reports whether any of the hosts is a target of an enabled after rule, directly or
// through a group.
func (s *CoordinationStore) HostsInAfterRules(ctx context.Context, hostIDs []string) (bool, error) {
	if len(hostIDs) == 0 {
		return false, nil
	}
	return s.db.DB(ctx).Queries.HostsInAfterRules(ctx, hostIDs)
}
