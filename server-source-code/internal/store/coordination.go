package store

import (
	"context"
	"errors"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ErrCoordinationRuleNotFound is returned for an unknown coordination rule.
var ErrCoordinationRuleNotFound = errors.New("coordination rule not found")

// CoordinationCycleError is returned when an after rule would make hosts wait on each other in a loop.
type CoordinationCycleError struct {
	// Cycle alternates rule names and host IDs, starting and ending at the rule being written.
	Cycle []string
}

func (e *CoordinationCycleError) Error() string {
	return "coordination rules would wait on each other: " + strings.Join(e.Cycle, " -> ")
}

// maxCycleCheckRows bounds the expanded after-rule graph the write-time cycle check reads.
const maxCycleCheckRows = 200000

// checkAfterCycle refuses an enabled after rule whose expanded graph (member waits on rule, rule waits on its
// predecessors that are not also its members) leads back to it.
func checkAfterCycle(ctx context.Context, q *db.Queries, ruleID string) error {
	rows, err := q.ListAfterRuleHosts(ctx)
	if err != nil {
		return err
	}
	if len(rows) > maxCycleCheckRows {
		return nil
	}
	names := map[string]string{}
	members := map[string]map[string]bool{}
	preds := map[string][]string{}
	memberOf := map[string][]string{}
	for _, r := range rows {
		names[r.RuleID] = r.Name
		if r.Role == "member" {
			if members[r.RuleID] == nil {
				members[r.RuleID] = map[string]bool{}
			}
			members[r.RuleID][r.HostID] = true
			memberOf[r.HostID] = append(memberOf[r.HostID], r.RuleID)
		}
	}
	for _, r := range rows {
		if r.Role == "predecessor" && !members[r.RuleID][r.HostID] {
			preds[r.RuleID] = append(preds[r.RuleID], r.HostID)
		}
	}
	if _, ok := names[ruleID]; !ok {
		return nil
	}
	type node struct {
		rule bool
		id   string
	}
	start := node{rule: true, id: ruleID}
	parent := map[node]node{start: start}
	queue := []node{start}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		var next []node
		if n.rule {
			for _, h := range preds[n.id] {
				next = append(next, node{id: h})
			}
		} else {
			for _, r := range memberOf[n.id] {
				next = append(next, node{rule: true, id: r})
			}
		}
		for _, m := range next {
			if m == start {
				var path []string
				for c := n; ; c = parent[c] {
					if c.rule {
						path = append(path, names[c.id])
					} else {
						path = append(path, c.id)
					}
					if c == start {
						break
					}
				}
				for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
					path[i], path[j] = path[j], path[i]
				}
				return &CoordinationCycleError{Cycle: append(path, names[ruleID])}
			}
			if _, seen := parent[m]; !seen {
				parent[m] = n
				queue = append(queue, m)
			}
		}
	}
	return nil
}

// CoordinationStore keeps the coordination rules that limit how many hosts are disrupted at once.
type CoordinationStore struct {
	db database.DBProvider
}

// NewCoordinationStore creates the store.
func NewCoordinationStore(d database.DBProvider) *CoordinationStore {
	return &CoordinationStore{db: d}
}

// CoordinationTarget is a group or host a rule covers, as a member or (for kind after) a predecessor.
type CoordinationTarget struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Role string `json:"role"`
}

// CoordinationRuleInput is a rule as written by the API.
type CoordinationRuleInput struct {
	Name        string
	Kind        string
	LimitCount  *int32
	RebootsOnly bool
	WaitMinutes *int32
	Enabled     bool
	Targets     []CoordinationTarget
}

// CoordinationRule is a rule with its targets.
type CoordinationRule struct {
	db.CoordinationRule
	Targets []CoordinationTarget
}

func withTargets(ctx context.Context, q *db.Queries, rules []db.CoordinationRule) ([]CoordinationRule, error) {
	ids := make([]string, len(rules))
	for i, r := range rules {
		ids[i] = r.ID
	}
	rows, err := q.ListCoordinationRuleTargets(ctx, ids)
	if err != nil {
		return nil, err
	}
	byRule := map[string][]CoordinationTarget{}
	for _, t := range rows {
		byRule[t.RuleID] = append(byRule[t.RuleID], CoordinationTarget{Type: t.TargetType, ID: t.TargetID, Role: t.Role})
	}
	out := make([]CoordinationRule, len(rules))
	for i, r := range rules {
		out[i] = CoordinationRule{CoordinationRule: r, Targets: byRule[r.ID]}
		if out[i].Targets == nil {
			out[i].Targets = []CoordinationTarget{}
		}
	}
	return out, nil
}

// List returns every rule with its targets.
func (s *CoordinationStore) List(ctx context.Context) ([]CoordinationRule, error) {
	q := s.db.DB(ctx).Queries
	rules, err := q.ListCoordinationRules(ctx)
	if err != nil {
		return nil, err
	}
	return withTargets(ctx, q, rules)
}

func getRule(ctx context.Context, q *db.Queries, id string) (*CoordinationRule, error) {
	r, err := q.GetCoordinationRule(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCoordinationRuleNotFound
	}
	if err != nil {
		return nil, err
	}
	out, err := withTargets(ctx, q, []db.CoordinationRule{r})
	if err != nil {
		return nil, err
	}
	return &out[0], nil
}

// Get returns one rule, or ErrCoordinationRuleNotFound.
func (s *CoordinationStore) Get(ctx context.Context, id string) (*CoordinationRule, error) {
	return getRule(ctx, s.db.DB(ctx).Queries, id)
}

func (s *CoordinationStore) write(ctx context.Context, fn func(q *db.Queries) error) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockCoordinationRuleWrites(ctx); err != nil {
		return err
	}
	if err := fn(q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func writeTargets(ctx context.Context, q *db.Queries, ruleID string, targets []CoordinationTarget) error {
	if err := q.DeleteCoordinationRuleTargets(ctx, ruleID); err != nil {
		return err
	}
	for _, t := range targets {
		var ok bool
		var err error
		if t.Type == "host" {
			ok, err = q.LockHostForPolicy(ctx, t.ID)
		} else {
			ok, err = q.LockHostGroupForPolicy(ctx, t.ID)
		}
		if err != nil {
			return err
		}
		if !ok {
			return ErrPolicyTargetNotFound
		}
		if err := q.InsertCoordinationRuleTarget(ctx, db.InsertCoordinationRuleTargetParams{RuleID: ruleID, TargetType: t.Type, TargetID: t.ID, Role: t.Role}); err != nil {
			return err
		}
	}
	return nil
}

// Create adds a rule; every target must be an existing host or group.
func (s *CoordinationStore) Create(ctx context.Context, in CoordinationRuleInput) (*CoordinationRule, error) {
	id := uuid.NewString()
	var out *CoordinationRule
	err := s.write(ctx, func(q *db.Queries) error {
		if err := q.InsertCoordinationRule(ctx, db.InsertCoordinationRuleParams{ID: id, Name: in.Name, Kind: in.Kind, LimitCount: in.LimitCount,
			RebootsOnly: in.RebootsOnly, WaitMinutes: in.WaitMinutes, Enabled: in.Enabled}); err != nil {
			return err
		}
		if err := writeTargets(ctx, q, id, in.Targets); err != nil {
			return err
		}
		if err := checkAfterCycle(ctx, q, id); err != nil {
			return err
		}
		var err error
		out, err = getRule(ctx, q, id)
		return err
	})
	return out, err
}

// Update replaces a rule and its targets and returns it before and after.
func (s *CoordinationStore) Update(ctx context.Context, id string, in CoordinationRuleInput) (*CoordinationRule, *CoordinationRule, error) {
	var before, after *CoordinationRule
	err := s.write(ctx, func(q *db.Queries) error {
		var err error
		if before, err = getRule(ctx, q, id); err != nil {
			return err
		}
		if _, err := q.UpdateCoordinationRule(ctx, db.UpdateCoordinationRuleParams{ID: id, Name: in.Name, Kind: in.Kind, LimitCount: in.LimitCount,
			RebootsOnly: in.RebootsOnly, WaitMinutes: in.WaitMinutes, Enabled: in.Enabled}); err != nil {
			return err
		}
		if err := writeTargets(ctx, q, id, in.Targets); err != nil {
			return err
		}
		if err := checkAfterCycle(ctx, q, id); err != nil {
			return err
		}
		after, err = getRule(ctx, q, id)
		return err
	})
	return before, after, err
}

// Delete removes a rule and returns it as it was.
func (s *CoordinationStore) Delete(ctx context.Context, id string) (*CoordinationRule, error) {
	var before *CoordinationRule
	err := s.write(ctx, func(q *db.Queries) error {
		var err error
		if before, err = getRule(ctx, q, id); err != nil {
			return err
		}
		_, err = q.DeleteCoordinationRule(ctx, id)
		return err
	})
	return before, err
}
