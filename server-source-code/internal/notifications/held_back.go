package notifications

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

const (
	TypeNotificationHeldBack = "notification_held_back"

	// EventHeldBack is the event type of a summary and of its entry in the delivery log. No rule can choose it.
	EventHeldBack = "alerts_held_back"
	// StatusHeldBack is the delivery log status of alerts that the limit kept from a destination.
	StatusHeldBack = "held_back"

	heldTTL = 24 * time.Hour
	// heldBatchTTL must be longer than asynq's longest wait between two tries.
	heldBatchTTL = time.Hour
	// heldSubjects is how many alerts a destination's record keeps one by one; more of them are only counted.
	heldSubjects = 5000
	summaryGap   = time.Minute
	summaryDelay = 2 * time.Second

	otherEvents    = "Other events"
	kindsInMessage = 20
	kindsInLog     = 5
)

// HeldBackPayload asks for the summary of what a destination did not get, or, with Alert set, for a delayed alert to be
// counted once its delay has passed.
type HeldBackPayload struct {
	Host          string     `json:"host,omitempty"`
	ContextID     string     `json:"context_id,omitempty"`
	DestinationID string     `json:"destination_id"`
	Slot          int64      `json:"slot,omitempty"`
	Alert         *HeldAlert `json:"alert,omitempty"`
}

type HeldAlert struct {
	Type      string `json:"type"`
	Rank      int    `json:"rank"`
	Subject   string `json:"subject"`
	CancelKey string `json:"cancel_key,omitempty"`
	EmittedAt int64  `json:"emitted_at,omitempty"`
}

func (p HeldBackPayload) key(name string) string {
	return tenantRedisKey(p.Host, "notif:"+name+":"+p.ContextID+":"+p.DestinationID)
}

func (p HeldBackPayload) owner() string { return strconv.FormatInt(p.Slot, 10) }

func heldSubject(ev Event) string {
	h := sha256.Sum256([]byte(ev.Type + "|" + eventRefID(ev)))
	return hex.EncodeToString(h[:16])
}

var recordHeldScript = redis.NewScript(`
if redis.call('HEXISTS', KEYS[1], ARGV[1]) == 0 and redis.call('HLEN', KEYS[1]) >= tonumber(ARGV[3]) then
	redis.call('HINCRBY', KEYS[1], '+' .. ARGV[2], 1)
else
	redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
end
redis.call('PEXPIRE', KEYS[1], ARGV[4])
return 1
`)

func (e *Emitter) holdBack(ctx context.Context, p HeldBackPayload, a HeldAlert, delay time.Duration) {
	ctx = context.WithoutCancel(ctx)
	if delay > 0 {
		p.Alert = &a
		e.enqueueHeld(ctx, p, asynq.ProcessIn(delay))
		return
	}
	err := recordHeldScript.Run(ctx, e.rdb, []string{p.key("held")}, a.Subject, strconv.Itoa(a.Rank)+" "+a.Type, heldSubjects, heldTTL.Milliseconds()).Err()
	if err != nil {
		e.warnHeld("notifications: held back alert not counted", p, err)
		return
	}
	p.Alert, p.Slot = nil, e.now().Unix()/60+1
	id := strings.Join([]string{"held", p.Host, p.ContextID, p.DestinationID, p.owner()}, ":")
	e.enqueueHeld(ctx, p, asynq.TaskID(id), asynq.ProcessAt(time.Unix(p.Slot*60, 0).Add(summaryDelay)))
}

func (e *Emitter) enqueueHeld(ctx context.Context, p HeldBackPayload, opts ...asynq.Option) {
	b, err := json.Marshal(p)
	if err == nil {
		opts = append(opts, asynq.Queue(QueueNotifications), asynq.MaxRetry(5))
		_, err = e.qc.EnqueueContext(ctx, asynq.NewTask(TypeNotificationHeldBack, b), opts...)
	}
	if err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) {
		e.warnHeld("notifications: summary of held back alerts not queued", p, err)
	}
}

func (e *Emitter) warnHeld(msg string, p HeldBackPayload, err error) {
	if e.log != nil {
		e.log.Warn(msg, "destination_id", p.DestinationID, "error", sanitizeLogValue(err.Error()))
	}
}

// gotThrough takes an alert out of the count when the same one reaches the destination after all.
func (e *Emitter) gotThrough(ctx context.Context, p HeldBackPayload, subject string) {
	_ = e.rdb.HDel(context.WithoutCancel(ctx), p.key("held"), subject).Err()
}

// CountDelayed counts a held back alert whose delay has passed, unless what it reports is over by now.
func (e *Emitter) CountDelayed(ctx context.Context, p HeldBackPayload) {
	if e == nil || e.rdb == nil || e.qc == nil || p.Alert == nil {
		return
	}
	a := *p.Alert
	if IsDelayedCancelled(e.rdb, p.Host, a.CancelKey, a.EmittedAt) {
		return
	}
	e.holdBack(ctx, p, a, 0)
}

// HeldBack is what one summary reports. ID stays the same when the job is tried again.
type HeldBack struct {
	ID    string
	Total int
	Kinds []HeldKind
	rank  int
}

type HeldKind struct {
	Type  string
	Count int
}

var takeHeldScript = redis.NewScript(`
local owner = redis.call('HGET', KEYS[2], '#owner')
if owner ~= ARGV[1] then
	if redis.call('EXISTS', KEYS[1]) == 0 then return {'none'} end
	if owner then return {'wait', '60000'} end
	local gap = redis.call('PTTL', KEYS[3])
	if gap > 0 then return {'wait', tostring(gap)} end
	redis.call('RENAME', KEYS[1], KEYS[2])
	redis.call('HSET', KEYS[2], '#owner', ARGV[1], '#id', ARGV[2])
end
redis.call('PEXPIRE', KEYS[2], ARGV[3])
local all = redis.call('HGETALL', KEYS[2])
table.insert(all, 1, 'have')
return all
`)

// TakeHeldBack moves the record into p's batch in one step. It returns the same batch when p's job is tried again, nil
// when there is nothing to report, and how long to wait while another summary is on its way or was just sent.
func TakeHeldBack(ctx context.Context, rdb *redis.Client, p HeldBackPayload) (*HeldBack, time.Duration, error) {
	keys := []string{p.key("held"), p.key("heldbatch"), p.key("heldgap")}
	res, err := takeHeldScript.Run(ctx, rdb, keys, p.owner(), uuid.NewString(), heldBatchTTL.Milliseconds()).StringSlice()
	if err != nil {
		return nil, 0, err
	}
	switch {
	case len(res) == 2 && res[0] == "wait":
		ms, _ := strconv.Atoi(res[1])
		return nil, max(time.Duration(ms)*time.Millisecond, time.Second), nil
	case len(res) == 0 || res[0] != "have":
		return nil, 0, nil
	}
	return parseHeld(res[1:]), 0, nil
}

func parseHeld(fields []string) *HeldBack {
	b := &HeldBack{}
	counts := map[string]int{}
	for i := 0; i+1 < len(fields); i += 2 {
		name, value, n := fields[i], fields[i+1], 1
		switch {
		case name == "#id":
			b.ID = value
			continue
		case strings.HasPrefix(name, "#"):
			continue
		case strings.HasPrefix(name, "+"):
			n, _ = strconv.Atoi(value)
			value = name[1:]
		}
		rank, typ, _ := strings.Cut(value, " ")
		r, _ := strconv.Atoi(rank)
		b.rank = max(b.rank, r)
		b.Total += n
		counts[typ] += n
	}
	for typ, n := range counts {
		b.Kinds = append(b.Kinds, HeldKind{typ, n})
	}
	slices.SortFunc(b.Kinds, func(x, y HeldKind) int {
		if first := cmp.Compare(newAccessOrder(x.Type), newAccessOrder(y.Type)); first != 0 {
			return first
		}
		return cmp.Or(cmp.Compare(y.Count, x.Count), strings.Compare(x.Type, y.Type))
	})
	return b
}

// FinishHeldBack ends p's batch. With a summary sent, the next one waits for summaryGap.
func FinishHeldBack(ctx context.Context, rdb *redis.Client, p HeldBackPayload) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	pipe := rdb.TxPipeline()
	pipe.Set(ctx, p.key("heldgap"), "1", summaryGap)
	pipe.Del(ctx, p.key("heldbatch"))
	_, err := pipe.Exec(ctx)
	return err
}

var newAccess = []struct{ typ, one, many string }{
	{"api_credential_created", "new API credential", "new API credentials"},
	{"mcp_client_added", "new MCP client", "new MCP clients"},
}

func newAccessOrder(typ string) int {
	for i, a := range newAccess {
		if a.typ == typ {
			return i
		}
	}
	return len(newAccess)
}

func (b *HeldBack) count(typ string) int {
	for _, k := range b.Kinds {
		if k.Type == typ {
			return k.Count
		}
	}
	return 0
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (b *HeldBack) kinds(limit int) string {
	var parts []string
	var order []string
	byLabel := map[string]int{}
	for _, k := range b.Kinds {
		label := eventLabels[k.Type]
		if label == "" {
			label = otherEvents
		}
		if _, seen := byLabel[label]; !seen {
			order = append(order, label)
		}
		byLabel[label] += k.Count
	}
	rest := 0
	for i, label := range order {
		if i >= limit {
			rest += byLabel[label]
			continue
		}
		parts = append(parts, fmt.Sprintf("%s (%d)", label, byLabel[label]))
	}
	if rest > 0 {
		parts = append(parts, fmt.Sprintf("other kinds (%d)", rest))
	}
	return strings.Join(parts, ", ")
}

func (b *HeldBack) LogText() string {
	return fmt.Sprintf("%d %s held back by the limit of %d messages a minute: %s.", b.Total, plural(b.Total, "alert", "alerts"), ratePerMinute, b.kinds(kindsInLog))
}

// Summary is the message that tells the destination about b. serverURL may be empty.
func (b *HeldBack) Summary(p HeldBackPayload, serverURL string) NotificationDeliverPayload {
	title := fmt.Sprintf("%d %s held back", b.Total, plural(b.Total, "alert was", "alerts were"))
	var counted, named []string
	included := 0
	for _, a := range newAccess {
		if n := b.count(a.typ); n > 0 {
			included += n
			counted = append(counted, fmt.Sprintf("%d %s", n, plural(n, a.one, a.many)))
			if n == 1 {
				named = append(named, "a "+a.one)
			} else {
				named = append(named, a.many)
			}
		}
	}
	lines := []string{
		fmt.Sprintf("PatchMon sends at most %d messages a minute to one destination, so it held back %d %s for this one.", ratePerMinute, b.Total, plural(b.Total, "alert", "alerts")),
		"Held back: " + b.kinds(kindsInMessage) + ".",
	}
	if included > 0 {
		title += ", including " + strings.Join(named, " and ")
		lines = append(lines, fmt.Sprintf("Includes %s: check that you expected %s.", strings.Join(counted, " and "), plural(included, "it", "each of them")))
	}
	lines = append(lines, fmt.Sprintf("If PatchMon raises %s again, it arrives as a message of its own.", plural(b.Total, "this alert", "one of these alerts")))

	byType := make(map[string]interface{}, len(b.Kinds))
	for _, k := range b.Kinds {
		byType[k.Type] = k.Count
	}
	meta := map[string]interface{}{"held_back_count": b.Total, "held_back_types": byType}
	if serverURL = strings.TrimRight(serverURL, "/"); serverURL != "" {
		meta["app_link"] = serverURL + "/reporting?tab=log"
	}
	return NotificationDeliverPayload{
		Host: p.Host, ContextID: p.ContextID, DestinationID: p.DestinationID,
		EventType: EventHeldBack, Severity: severityNames[max(b.rank, 2)], Title: title, Message: strings.Join(lines, "\n"),
		EventFingerprint: b.ID, Metadata: meta,
	}
}

var severityNames = map[int]string{2: "warning", 3: "error", 4: "critical"}
