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

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

const (
	TypeNotificationHeldBack = "notification_held_back"

	EventHeldBack  = "alerts_held_back"
	StatusHeldBack = "held_back"

	heldTTL = 24 * time.Hour
	// heldLease must be longer than asynq's longest wait between two tries: a batch without a lease belongs to a dead job.
	heldLease = 15 * time.Minute
	// heldSubjects is how many alerts a destination's record keeps one by one; more of them are only counted.
	heldSubjects = 5000
	// summaryGap is under a minute, so that the job of the next minute is not put off by another one.
	summaryGap   = 55 * time.Second
	summaryDelay = 2 * time.Second

	kindsInMessage = 20
	// kindsInLog keeps the entry within the 500 characters that the delivery log shows.
	kindsInLog = 3
	powerful   = "can start patching or reboot hosts"

	flagPatch   = "p"
	flagReboot  = "r"
	flagDelayed = "d"
	flagEarlier = "e"
)

// HeldBackPayload is the job that reports what a destination did not get. Slot is the minute it is for.
type HeldBackPayload struct {
	Host          string `json:"host,omitempty"`
	ContextID     string `json:"context_id,omitempty"`
	DestinationID string `json:"destination_id"`
	Slot          int64  `json:"slot,omitempty"`
}

// heldFor has no host on a server with one context: there requests carry none and jobs the proxy's hostname.
func heldFor(ctx context.Context, host, destinationID string) HeldBackPayload {
	p := HeldBackPayload{Host: host, ContextID: hostctx.ContextID(ctx), DestinationID: destinationID}
	if p.ContextID == "" && !multiContextEnabled() {
		p.Host = ""
	}
	return p
}

func (p HeldBackPayload) keys() []string {
	var out []string
	for _, name := range []string{"held", "heldbatch", "heldlease", "heldgap"} {
		out = append(out, tenantRedisKey(p.Host, "notif:"+name+":"+p.ContextID+":"+p.DestinationID))
	}
	return out
}

func heldSubject(ev Event) string {
	h := sha256.Sum256([]byte(ev.Type + "|" + eventRefID(ev)))
	return hex.EncodeToString(h[:16])
}

func heldValue(ev Event, delayed bool) string {
	flags := ""
	if on, _ := ev.Metadata["can_start_patching"].(bool); on {
		flags += flagPatch
	}
	if on, _ := ev.Metadata["can_reboot_hosts"].(bool); on {
		flags += flagReboot
	}
	for _, cancelled := range cancelPairs {
		if delayed && cancelled == ev.Type {
			flags += flagDelayed
		}
	}
	return fmt.Sprintf("%d %s %s", SeverityRank(ev.Severity), ev.Type, flags)
}

const luaHold = `
local function hold(key, subject, value, cap)
	if redis.call('HEXISTS', key, subject) == 1 then
		redis.call('HSET', key, '#least', 1)
	elseif redis.call('HLEN', key) >= tonumber(cap) then
		redis.call('HINCRBY', key, '+' .. value, 1)
		redis.call('HSET', key, '#least', 1)
	else
		redis.call('HSET', key, subject, value)
	end
end
`

var recordHeldScript = redis.NewScript(luaHold + `
hold(KEYS[1], ARGV[1], ARGV[2], ARGV[3])
redis.call('PEXPIRE', KEYS[1], ARGV[4])
return 1
`)

func (e *Emitter) holdBack(ctx context.Context, p HeldBackPayload, ev Event, delayed bool) {
	ctx = context.WithoutCancel(ctx)
	err := recordHeldScript.Run(ctx, e.rdb, p.keys()[:1], heldSubject(ev), heldValue(ev, delayed), heldSubjects, heldTTL.Milliseconds()).Err()
	if err != nil {
		e.warnHeld("notifications: held back alert not counted", p, err)
		return
	}
	e.QueueSummary(ctx, p, 0)
}

// QueueSummary queues p's job for the first minute that starts after the wait; there is one job for each minute.
func (e *Emitter) QueueSummary(ctx context.Context, p HeldBackPayload, after time.Duration) {
	p.Slot = e.now().Add(after).Unix()/60 + 1
	id := fmt.Sprintf("held:%s:%s:%s:%d", p.Host, p.ContextID, p.DestinationID, p.Slot)
	b, err := json.Marshal(p)
	if err == nil {
		_, err = e.qc.EnqueueContext(ctx, asynq.NewTask(TypeNotificationHeldBack, b), asynq.Queue(QueueNotifications), asynq.MaxRetry(5),
			asynq.TaskID(id), asynq.ProcessAt(time.Unix(p.Slot*60, 0).Add(summaryDelay)))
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
func (e *Emitter) gotThrough(ctx context.Context, p HeldBackPayload, ev Event) {
	pipe := e.rdb.TxPipeline()
	for _, key := range p.keys()[:2] {
		pipe.HDel(ctx, key, heldSubject(ev))
	}
	_, _ = pipe.Exec(context.WithoutCancel(ctx))
}

var takeHeldScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[2]) == 1 then
	local owner = redis.call('GET', KEYS[3])
	if owner and owner ~= ARGV[1] then return {'wait', '60000'} end
else
	if redis.call('HLEN', KEYS[1]) == redis.call('HEXISTS', KEYS[1], '#least') then
		redis.call('DEL', KEYS[1])
		return {'none'}
	end
	local gap = redis.call('PTTL', KEYS[4])
	if gap > 0 then return {'wait', tostring(gap)} end
	redis.call('RENAME', KEYS[1], KEYS[2])
	redis.call('HSET', KEYS[2], '#id', ARGV[2])
end
redis.call('SET', KEYS[3], ARGV[1], 'PX', ARGV[3])
local all = redis.call('HGETALL', KEYS[2])
table.insert(all, 1, 'have')
return all
`)

// TakeHeldBack moves the record into a batch in one step. The job that took it gets the same batch again on a retry, and
// so does a later job once the lease of a dead one has ended. Otherwise it returns nil, and how long to wait if there is
// something to wait for.
func TakeHeldBack(ctx context.Context, rdb *redis.Client, p HeldBackPayload) (*HeldBack, time.Duration, error) {
	res, err := takeHeldScript.Run(ctx, rdb, p.keys(), p.Slot, uuid.NewString(), heldLease.Milliseconds()).StringSlice()
	if err != nil {
		return nil, 0, err
	}
	switch res[0] {
	case "have":
		return parseHeld(res[1:]), 0, nil
	case "wait":
		ms, err := strconv.Atoi(res[1])
		return nil, time.Duration(ms) * time.Millisecond, err
	}
	return nil, 0, nil
}

const (
	StepLogged = "#logged"
	StepSent   = "#sent"
)

// MarkHeldBack records a step of the batch, so that it is not done twice.
func MarkHeldBack(ctx context.Context, rdb *redis.Client, p HeldBackPayload, step string) error {
	return rdb.HSet(context.WithoutCancel(ctx), p.keys()[1], step, 1).Err()
}

func FinishHeldBack(ctx context.Context, rdb *redis.Client, p HeldBackPayload) error {
	k := p.keys()
	pipe := rdb.TxPipeline()
	pipe.Set(ctx, k[3], "1", summaryGap)
	pipe.Del(ctx, k[1], k[2])
	_, err := pipe.Exec(context.WithoutCancel(ctx))
	return err
}

var putBackScript = redis.NewScript(luaHold + `
if redis.call('GET', KEYS[3]) ~= ARGV[1] or redis.call('EXISTS', KEYS[2]) == 0 then return 0 end
local all = redis.call('HGETALL', KEYS[2])
if redis.call('HEXISTS', KEYS[2], '#sent') == 1 then all = {} end
local logged = redis.call('HEXISTS', KEYS[2], '#logged') == 1
local function mark(value)
	if logged and string.sub(value, -1) ~= 'e' then return value .. 'e' end
	return value
end
for i = 1, #all, 2 do
	local name, value = all[i], all[i + 1]
	if string.sub(name, 1, 1) == '+' then
		redis.call('HINCRBY', KEYS[1], '+' .. mark(string.sub(name, 2)), value)
	elseif name == '#least' then
		redis.call('HSET', KEYS[1], name, 1)
	elseif string.sub(name, 1, 1) ~= '#' then
		hold(KEYS[1], name, mark(value), ARGV[2])
	end
end
local left = redis.call('PTTL', KEYS[2])
if redis.call('PTTL', KEYS[1]) < left then redis.call('PEXPIRE', KEYS[1], left) end
redis.call('DEL', KEYS[2], KEYS[3])
return 1
`)

// PutBackHeld returns the batch of a job that gave up to the record, for the next summary.
func PutBackHeld(ctx context.Context, rdb *redis.Client, p HeldBackPayload) error {
	return putBackScript.Run(context.WithoutCancel(ctx), rdb, p.keys()[:3], p.Slot, heldSubjects).Err()
}

// HeldBack is what one summary reports. ID stays the same when the job is tried again.
type HeldBack struct {
	ID           string
	Logged, Sent bool
	atLeast      bool
	alerts       []heldAlerts
}

type heldAlerts struct {
	rank, n    int
	typ, flags string
}

func parseHeld(fields []string) *HeldBack {
	b := &HeldBack{}
	for i := 0; i+1 < len(fields); i += 2 {
		name, value, n := fields[i], fields[i+1], 1
		switch name {
		case "#id":
			b.ID = value
		case StepLogged:
			b.Logged = true
		case StepSent:
			b.Sent = true
		case "#least":
			b.atLeast = true
		}
		if strings.HasPrefix(name, "#") {
			continue
		}
		if strings.HasPrefix(name, "+") {
			n, _ = strconv.Atoi(value)
			value = name[1:]
		}
		rank, rest, _ := strings.Cut(value, " ")
		a := heldAlerts{n: n}
		a.rank, _ = strconv.Atoi(rank)
		a.typ, a.flags, _ = strings.Cut(rest, " ")
		b.alerts = append(b.alerts, a)
	}
	return b
}

func (b *HeldBack) count(match func(heldAlerts) bool) int {
	n := 0
	for _, a := range b.alerts {
		if match(a) {
			n += a.n
		}
	}
	return n
}

func anyAlert(heldAlerts) bool { return true }

// Empty is true when every alert got through since, or when the batch expired.
func (b *HeldBack) Empty() bool { return b.count(anyAlert) == 0 }

func flagged(flags string) func(heldAlerts) bool {
	return func(a heldAlerts) bool { return strings.ContainsAny(a.flags, flags) }
}

func (b *HeldBack) kinds(delayed bool, limit int) string {
	byLabel := map[string]int{}
	for _, a := range b.alerts {
		if flagged(flagDelayed)(a) == delayed {
			byLabel[cmp.Or(eventLabels[a.typ], "Other events")] += a.n
		}
	}
	order := make([]string, 0, len(byLabel))
	for label := range byLabel {
		order = append(order, label)
	}
	slices.SortFunc(order, func(x, y string) int {
		return cmp.Or(cmp.Compare(accessOrder(x), accessOrder(y)), cmp.Compare(byLabel[y], byLabel[x]), strings.Compare(x, y))
	})
	var parts []string
	rest := 0
	for i, label := range order {
		if i < limit {
			parts = append(parts, fmt.Sprintf("%s (%d)", label, byLabel[label]))
		} else {
			rest += byLabel[label]
		}
	}
	if rest > 0 {
		parts = append(parts, fmt.Sprintf("other kinds (%d)", rest))
	}
	return strings.Join(parts, ", ")
}

var newAccess = []struct{ typ, one, many string }{
	{"api_credential_created", "new API credential", "new API credentials"},
	{"mcp_client_added", "new MCP client", "new MCP clients"},
}

func accessOrder(label string) int {
	for i, a := range newAccess {
		if eventLabels[a.typ] == label {
			return i
		}
	}
	return len(newAccess)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// access names the new ways into PatchMon among the alerts, and how many of them are powerful.
func (b *HeldBack) access() (text string, n int) {
	var parts []string
	for _, a := range newAccess {
		count := b.count(func(h heldAlerts) bool { return h.typ == a.typ })
		if count == 0 {
			continue
		}
		n += count
		part := fmt.Sprintf("%d %s", count, plural(count, a.one, a.many))
		strong := b.count(func(h heldAlerts) bool { return h.typ == a.typ && flagged(flagPatch+flagReboot)(h) })
		switch {
		case strong > 0 && count == 1:
			part += ", which " + powerful
		case strong > 0:
			part += fmt.Sprintf(", %d of which %s", strong, powerful)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", and "), n
}

func (b *HeldBack) total() string {
	n := b.count(anyAlert)
	text := fmt.Sprintf("%d %s", n, plural(n, "alert", "alerts"))
	if b.atLeast {
		return "at least " + text
	}
	return text
}

func upperFirst(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// LogText is empty when an earlier entry in the delivery log has every alert already.
func (b *HeldBack) LogText() string {
	fresh := &HeldBack{atLeast: b.atLeast}
	for _, a := range b.alerts {
		if !flagged(flagEarlier)(a) {
			fresh.alerts = append(fresh.alerts, a)
		}
	}
	if len(fresh.alerts) == 0 {
		return ""
	}
	var parts []string
	if kinds := fresh.kinds(false, kindsInLog); kinds != "" {
		parts = append(parts, kinds)
	}
	if kinds := fresh.kinds(true, kindsInLog); kinds != "" {
		parts = append(parts, "before their delay had passed: "+kinds)
	}
	text := fmt.Sprintf("%s held back by the limit of %d messages a minute", upperFirst(fresh.total()), ratePerMinute)
	if access, n := fresh.access(); n > 0 {
		text += ", including " + access
	}
	return text + ": " + strings.Join(parts, "; ") + "."
}

func (b *HeldBack) Summary(p HeldBackPayload, serverURL string) NotificationDeliverPayload {
	all, delayed, earlier := b.count(anyAlert), b.count(flagged(flagDelayed)), b.count(flagged(flagEarlier))
	access, news := b.access()
	title := upperFirst(b.total()) + plural(all, " was held back", " were held back")
	lines := []string{fmt.Sprintf("PatchMon sends at most %d messages a minute to one destination, so it held back %s for this one.", ratePerMinute, b.total())}
	if kinds := b.kinds(false, kindsInMessage); kinds != "" {
		lines = append(lines, "Held back: "+kinds+".")
	}
	if news > 0 {
		title += ", including " + access
		lines = append(lines, fmt.Sprintf("Includes %s: check that you expected %s.", access, plural(news, "it", "each of them")))
	}
	if delayed > 0 {
		lines = append(lines, fmt.Sprintf("Also held back before their delay had passed: %s. They may have resolved since.", b.kinds(true, kindsInMessage)))
	}
	if earlier > 0 {
		lines = append(lines, fmt.Sprintf("From an earlier summary that could not be delivered: %d.", earlier))
	}
	if all > news {
		lines = append(lines, fmt.Sprintf("If PatchMon raises one of %s again, that alert is sent or counted again.", plural(min(news, 1)+1, "these alerts", "the other alerts")))
	}

	meta := map[string]interface{}{
		"held_back_count": all, "held_back_at_least": b.atLeast,
		"held_back_can_start_patching": b.count(flagged(flagPatch)), "held_back_can_reboot_hosts": b.count(flagged(flagReboot)),
	}
	byType, rank := map[string]int{}, SeverityRank("warning")
	for _, a := range b.alerts {
		byType[a.typ] += a.n
		rank = max(rank, a.rank)
	}
	meta["held_back_types"] = byType
	if serverURL = strings.TrimRight(serverURL, "/"); serverURL != "" {
		meta["app_link"] = serverURL + "/reporting?tab=log"
	}
	return NotificationDeliverPayload{
		Host: p.Host, ContextID: p.ContextID, DestinationID: p.DestinationID,
		EventType: EventHeldBack, Severity: []string{"warning", "error", "critical"}[rank-2], Title: title, Message: strings.Join(lines, "\n"),
		EventFingerprint: b.ID, Metadata: meta,
	}
}
