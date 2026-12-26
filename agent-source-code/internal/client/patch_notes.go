package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	patchNoteSuffix  = ".run"
	patchNoteMaxSize = 1024

	patchCutOffMessage = "The agent or the host stopped during this patch run, so its result is not known. Check the packages on the host before you patch it again."
)

// PatchNote names a patch run whose end has not been reported yet.
type PatchNote struct {
	RunID     string    `json:"run_id"`
	StartedAt time.Time `json:"started_at"`
	// Service is true when the agent's systemd service started the run, so that systemd ends what the run started.
	Service bool `json:"service"`
}

func (c *Client) patchNotePath(runID string) string {
	return filepath.Join(c.patchOutboxDir(), strings.TrimSuffix(patchReceiptName(runID), ".json")+patchNoteSuffix)
}

// NotePatchRun leaves a note on disk that the run has started.
func (c *Client) NotePatchRun(runID string, startedAt time.Time, service bool) error {
	raw, err := json.Marshal(PatchNote{RunID: runID, StartedAt: startedAt.UTC(), Service: service})
	if err != nil {
		return err
	}
	if err := c.checkPatchDir(); err != nil {
		return err
	}
	return writePatchReceipt(c.patchOutboxDir(), c.patchNotePath(runID), raw)
}

// ForgetPatchRun removes the run's note.
func (c *Client) ForgetPatchRun(runID string) {
	if c.checkPatchDir() != nil {
		return
	}
	if err := os.Remove(c.patchNotePath(runID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		c.logger.WithError(err).Warn("The note about a finished patch run could not be removed")
	}
}

// LeftPatchRuns returns the runs whose note is still on disk and whose result is not. It removes every other note.
func (c *Client) LeftPatchRuns() ([]PatchNote, error) {
	if err := c.checkPatchDir(); err != nil {
		return nil, err
	}
	dir := c.patchOutboxDir()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var left []PatchNote
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), patchNoteSuffix) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		note, err := readPatchNote(path)
		switch {
		case err == nil && filepath.Base(c.patchNotePath(note.RunID)) != e.Name():
			err = errors.New("its name does not match its run")
		case err == nil && patchOutboxNow().Sub(note.StartedAt) > patchReceiptMaxAge:
			err = errors.New("it is too old")
		}
		if err == nil {
			if !hasPatchReceipt(filepath.Join(dir, patchReceiptName(note.RunID))) {
				left = append(left, note)
				continue
			}
		} else {
			c.logger.WithError(err).Warn("Removing a note about a patch run that cannot be used")
		}
		if err := os.Remove(path); err != nil {
			c.logger.WithError(err).Warn("A note about a patch run could not be removed")
		}
	}
	return left, nil
}

func hasPatchReceipt(path string) bool {
	for _, p := range []string{path, path + patchRejectedSuffix} {
		if _, err := os.Lstat(p); err == nil {
			return true
		}
	}
	return false
}

func readPatchNote(path string) (PatchNote, error) {
	var note PatchNote
	info, err := os.Lstat(path)
	if err != nil {
		return note, err
	}
	if !info.Mode().IsRegular() {
		return note, errors.New("it is not a regular file")
	}
	if info.Size() > patchNoteMaxSize {
		return note, fmt.Errorf("it has %d bytes", info.Size())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return note, err
	}
	if err := json.Unmarshal(raw, &note); err != nil {
		return note, err
	}
	if note.RunID == "" || note.StartedAt.IsZero() {
		return note, errors.New("it names no run")
	}
	return note, nil
}

// SendPatchCutOff reports that the agent or the host stopped during the run. The note stays until the server has
// answered. Servers before 2.2.0 acknowledge the report and change nothing.
func (c *Client) SendPatchCutOff(ctx context.Context, runID string) error {
	body := map[string]string{"stage": "interrupted", "error_message": patchCutOffMessage}
	err := c.postPatchJSON(ctx, c.patchOutputURL(runID), body, "interrupted patch run")
	if err != nil && !patchRejected(err) {
		return err
	}
	if err != nil {
		c.logger.WithError(err).Warn("The server does not take the report about an interrupted patch run")
	}
	c.ForgetPatchRun(runID)
	return nil
}
