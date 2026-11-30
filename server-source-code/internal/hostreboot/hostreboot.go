// Package hostreboot asks an agent to restart its host and waits for the agent
// to confirm that the restart was scheduled.
package hostreboot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

// Delay bounds in minutes. The agent enforces the same range. There is no
// immediate restart: the agent needs time to confirm, and logged-in users to be
// warned.
const (
	MinDelayMinutes     = 1
	MaxDelayMinutes     = 60
	DefaultDelayMinutes = 1
	MaxReasonLength     = 200

	defaultReason = "Requested by an operator"
)

// Code is the outcome of one reboot request.
type Code string

// Outcomes. CodeNoResponse means the host may or may not restart.
const (
	CodeScheduled    Code = "scheduled"
	CodeNotNeeded    Code = "not_needed"
	CodeBlocked      Code = "blocked"
	CodePatchRunning Code = "patch_running"
	CodeNotConnected Code = "not_connected"
	CodeRefused      Code = "refused"
	CodeNoResponse   Code = "no_response"
	CodeError        Code = "error"
)

// Result is the outcome of one reboot request, with text fit to show a user.
type Result struct {
	Code    Code
	Message string
}

// Sender is the part of the agent registry a reboot needs.
type Sender interface {
	IsConnected(apiID string) bool
	SendJSON(apiID string, v any) error
}

// Hosts reports whether a host is being patched.
type Hosts interface {
	HasActivePatchRun(ctx context.Context, hostID string) (bool, error)
}

// Acks carries agent replies between server processes: the agent may be
// connected to a different one from the process that sent the request.
type Acks interface {
	SetRebootResult(ctx context.Context, apiID, requestID string, result store.RebootResult) error
	TakeRebootResult(ctx context.Context, apiID, requestID string) (*store.RebootResult, error)
}

// Service sends reboot requests.
type Service struct {
	hosts  Hosts
	agents Sender
	acks   Acks

	blocked map[string]bool

	ackWait time.Duration
	ackPoll time.Duration
}

// New creates a Service.
func New(hosts Hosts, agents Sender, acks Acks) *Service {
	return &Service{hosts: hosts, agents: agents, acks: acks, ackWait: 10 * time.Second, ackPoll: 200 * time.Millisecond}
}

// WithAckWait overrides how long to wait for the agent's reply.
func (s *Service) WithAckWait(d time.Duration) *Service {
	s.ackWait = d
	return s
}

// WithBlockedHosts sets the hosts that must never be restarted, by host ID.
func (s *Service) WithBlockedHosts(ids []string) *Service {
	s.blocked = make(map[string]bool, len(ids))
	for _, id := range ids {
		s.blocked[strings.ToLower(id)] = true
	}
	return s
}

// CleanReason makes operator text safe to broadcast to terminals.
func CleanReason(reason string) string {
	reason = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(reason, ""))
	reason = strings.Join(strings.Fields(reason), " ")
	if r := []rune(reason); len(r) > MaxReasonLength {
		reason = strings.TrimSpace(string(r[:MaxReasonLength]))
	}
	if reason == "" {
		return defaultReason
	}
	return reason
}

// Request restarts one host that reports needing it. delayMinutes must be
// within the bounds above and reason must have been through CleanReason.
func (s *Service) Request(ctx context.Context, host *models.Host, delayMinutes int, reason string) Result {
	if s.blocked[strings.ToLower(host.ID)] {
		return Result{CodeBlocked, "Restarting this host is blocked by the server configuration"}
	}
	if host.NeedsReboot == nil || !*host.NeedsReboot {
		return Result{CodeNotNeeded, "Host does not report needing a restart"}
	}
	active, err := s.hosts.HasActivePatchRun(ctx, host.ID)
	if err != nil {
		return Result{CodeError, "Failed to check for an active patch run"}
	}
	if active {
		return Result{CodePatchRunning, "A patch run is in progress on this host"}
	}
	if !s.agents.IsConnected(host.ApiID) {
		return Result{CodeNotConnected, "Agent is not connected"}
	}
	requestID := uuid.NewString()
	if err := s.agents.SendJSON(host.ApiID, map[string]any{
		"type":                 "reboot_host",
		"request_id":           requestID,
		"reboot_delay_minutes": delayMinutes,
		"reboot_reason":        reason,
	}); err != nil {
		return Result{CodeNotConnected, "Failed to reach the agent"}
	}
	return s.await(ctx, host.ApiID, requestID)
}

func (s *Service) await(ctx context.Context, apiID, requestID string) Result {
	ctx, cancel := context.WithTimeout(ctx, s.ackWait)
	defer cancel()
	tick := time.NewTicker(s.ackPoll)
	defer tick.Stop()
	for {
		ack, err := s.acks.TakeRebootResult(ctx, apiID, requestID)
		if err == nil && ack != nil {
			if ack.OK {
				return Result{CodeScheduled, "Restart scheduled"}
			}
			if ack.Error == "" {
				return Result{CodeRefused, "The agent could not schedule the restart"}
			}
			return Result{CodeRefused, ack.Error}
		}
		select {
		case <-ctx.Done():
			return Result{CodeNoResponse, "The agent did not confirm the restart. It may be too old to support it; check the host before trying again."}
		case <-tick.C:
		}
	}
}

// HandleAgentResult records a reboot_result message from an agent. The reply is
// keyed by the connection's own api_id, so one agent cannot answer for another.
func (s *Service) HandleAgentResult(ctx context.Context, apiID string, raw []byte) {
	var msg struct {
		RequestID string `json:"request_id"`
		OK        bool   `json:"ok"`
		Error     string `json:"error"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil || uuid.Validate(msg.RequestID) != nil {
		return
	}
	result := store.RebootResult{OK: msg.OK}
	if !msg.OK && strings.TrimSpace(msg.Error) != "" {
		result.Error = CleanReason(msg.Error)
	}
	_ = s.acks.SetRebootResult(ctx, apiID, msg.RequestID, result)
}

var _ Acks = (*store.IntegrationStatusStore)(nil)

// ValidDelay returns the delay to use, or an error when it is out of range.
func ValidDelay(minutes *int) (int, error) {
	if minutes == nil {
		return DefaultDelayMinutes, nil
	}
	if *minutes < MinDelayMinutes || *minutes > MaxDelayMinutes {
		return 0, errors.New("delay_minutes must be between 1 and 60")
	}
	return *minutes, nil
}
