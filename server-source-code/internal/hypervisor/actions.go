package hypervisor

import "encoding/json"

// Action settings of a policy.
const (
	ActionPhasePre      = "pre"
	ActionGuestSnapshot = "guest_snapshot"
	OnFailureBlock      = "block"
	OnFailureContinue   = "continue"
	DefaultKeepDays     = 3
	MaxKeepDays         = 14
)

// Action is something a policy does around a patch run.
type Action struct {
	Phase     string `json:"phase"`
	Kind      string `json:"kind"`
	OnFailure string `json:"on_failure"`
	KeepDays  int32  `json:"keep_days"`
}

// ParseActions reads the actions stored on a run.
func ParseActions(raw []byte) ([]Action, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var a []Action
	err := json.Unmarshal(raw, &a)
	return a, err
}

// SnapshotAction returns the snapshot action, or nil.
func SnapshotAction(actions []Action) *Action {
	for i := range actions {
		if actions[i].Phase == ActionPhasePre && actions[i].Kind == ActionGuestSnapshot {
			return &actions[i]
		}
	}
	return nil
}
