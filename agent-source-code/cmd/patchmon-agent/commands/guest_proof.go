package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"patchmon-agent/internal/hypervisor"
)

const (
	capabilityGuestProof = "guest-proof"

	guestProofMinTTL = 10 * time.Second
	guestProofMaxTTL = 10 * time.Minute
)

var guestProofMu sync.Mutex

type guestProofMessage struct {
	Proof      string `json:"proof"`
	TTLSeconds int    `json:"ttl_seconds"`
}

// handleGuestProof writes the server's one-time value where the hypervisor's agent reads it, and removes it after its TTL.
func handleGuestProof(data []byte) {
	var m guestProofMessage
	if err := json.Unmarshal(data, &m); err != nil || !hypervisor.ProofPattern.MatchString(m.Proof) {
		logger.Warn("guest_proof: ignored a message without a valid proof")
		return
	}
	guestProofMu.Lock()
	defer guestProofMu.Unlock()
	if err := writeGuestProof(m.Proof); err != nil {
		logger.WithError(err).Warn("guest_proof: the proof could not be written, so the link to the hypervisor cannot be verified")
		return
	}
	ttl := time.Duration(min(max(m.TTLSeconds, 0), 3600)) * time.Second
	time.AfterFunc(min(max(ttl, guestProofMinTTL), guestProofMaxTTL), func() { removeGuestProof(m.Proof) })
}

// removeGuestProof removes the proof file. With a proof it leaves a newer one alone.
func removeGuestProof(proof string) {
	guestProofMu.Lock()
	defer guestProofMu.Unlock()
	path, err := guestProofPath()
	if err != nil {
		return
	}
	if proof != "" {
		current, err := os.ReadFile(path)
		if err != nil || strings.TrimSpace(string(current)) != proof {
			return
		}
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		logger.WithError(err).Warn("guest_proof: the proof file could not be removed")
	}
}

func replaceFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
