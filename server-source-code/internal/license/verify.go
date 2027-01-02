package license

import (
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

// State is the licence state of one context.
type State string

// Licence states.
const (
	StateUnlicensed State = "unlicensed"
	StateActive     State = "active"
	StateGrace      State = "grace"
	StateReadOnly   State = "read_only"
	StateInvalid    State = "invalid"
)

// ModuleState is the state of one module in a context.
type ModuleState string

// Module states.
const (
	ModuleActive   ModuleState = "active"
	ModuleReadOnly ModuleState = "read_only"
	ModuleAbsent   ModuleState = "absent"
)

const (
	clockRollbackTolerance = 48 * time.Hour
	startTolerance         = 5 * time.Minute
)

// ReasonClockRollback marks a read-only state caused by the clock moving backwards.
const ReasonClockRollback = "clock_rollback"

// Verified is the result of checking a stored licence document.
type Verified struct {
	State     State
	Reason    string
	Payload   *licfmt.Payload
	Kid       string
	Class     licfmt.Class
	GraceEnds time.Time
	Modules   []string
	Limits    map[string]int
	Recompute time.Time
}

// Usable reports whether the licence currently grants its modules and caps.
func (v Verified) Usable() bool {
	return v.State == StateActive || v.State == StateGrace
}

// Trial reports whether the verified document is a trial.
func (v Verified) Trial() bool {
	return v.Payload != nil && v.Payload.Trial
}

// OverLimitMode returns the licence's over-limit mode, defaulting to warn.
func (v Verified) OverLimitMode() string {
	if v.Payload != nil && v.Payload.OverLimit == licfmt.OverLimitBlock {
		return licfmt.OverLimitBlock
	}
	return licfmt.OverLimitWarn
}

type verifyInput struct {
	token          string
	keyring        licfmt.Keyring
	installID      string
	now            time.Time
	highWater      time.Time
	clockHighWater time.Time
}

func (in verifyInput) clockRolledBack() bool {
	return (!in.clockHighWater.IsZero() && in.now.Before(in.clockHighWater.Add(-clockRollbackTolerance))) ||
		(!in.highWater.IsZero() && in.now.Before(in.highWater.Add(-clockRollbackTolerance)))
}

func evaluate(in verifyInput) Verified {
	if in.token == "" {
		return Verified{State: StateUnlicensed, Recompute: in.now.Add(time.Hour)}
	}
	rollback := in.clockRolledBack()
	opts := licfmt.Options{InstallID: in.installID, Now: in.now, HighWater: in.highWater, KnownModules: knownModules(), KnownLimits: knownLimitKeys()}
	res, err := licfmt.Verify(in.token, in.keyring, opts)
	if licfmt.CodeOf(err) == licfmt.CodeNotYetValid {
		if early, ok := startsSoon(in, opts); ok {
			res, err = early, nil
		}
	}
	if err == nil {
		v := fromResult(res, in.now)
		if rollback {
			v.State = StateReadOnly
			v.Reason = ReasonClockRollback
			v.Modules = eeOnly(v.Modules)
			v.Limits = nil
		}
		return v
	}
	code := licfmt.CodeOf(err)
	if code == licfmt.CodeExpired {
		if v, ok := readOnlyFromExpired(in, opts); ok {
			return v
		}
	}
	return Verified{State: StateInvalid, Reason: string(code), Recompute: in.now.Add(time.Hour)}
}

func startsSoon(in verifyInput, opts licfmt.Options) (*licfmt.Result, bool) {
	opts.Now = in.now.Add(startTolerance)
	res, err := licfmt.Verify(in.token, in.keyring, opts)
	if err != nil {
		return nil, false
	}
	res.InGrace = false
	return res, true
}

func fromResult(res *licfmt.Result, now time.Time) Verified {
	p := res.Payload
	v := Verified{
		State:     StateActive,
		Payload:   p,
		Kid:       res.Kid,
		Class:     res.Class,
		GraceEnds: res.GraceEnds,
		Modules:   res.Modules,
		Limits:    res.Limits,
	}
	next := now.Add(time.Hour)
	if res.InGrace {
		v.State = StateGrace
	} else if p.Expires.Before(next) {
		next = p.Expires.Add(time.Second)
	}
	if res.GraceEnds.Before(next) {
		next = res.GraceEnds.Add(time.Second)
	}
	v.Recompute = next
	return v
}

func readOnlyFromExpired(in verifyInput, opts licfmt.Options) (Verified, bool) {
	parts, err := licfmt.SplitToken(in.token)
	if err != nil {
		return Verified{}, false
	}
	raw, err := licfmt.B64Decode(parts.PayloadB64)
	if err != nil {
		return Verified{}, false
	}
	claimed, err := licfmt.ParsePayload(raw)
	if err != nil {
		return Verified{}, false
	}
	opts.Now = claimed.Expires
	opts.HighWater = time.Time{}
	res, err := licfmt.Verify(in.token, in.keyring, opts)
	if err != nil || !res.Payload.Expires.Equal(claimed.Expires) {
		return Verified{}, false
	}
	return Verified{
		State:     StateReadOnly,
		Payload:   res.Payload,
		Kid:       res.Kid,
		Class:     res.Class,
		GraceEnds: res.GraceEnds,
		Modules:   eeOnly(res.Modules),
		Recompute: in.now.Add(time.Hour),
	}, true
}

func eeOnly(mods []string) []string {
	out := []string{}
	for _, m := range mods {
		if !isCoreModule(m) {
			out = append(out, m)
		}
	}
	return out
}
