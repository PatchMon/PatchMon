package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	patchReceiptMaxAge       = 7 * 24 * time.Hour
	patchReplayBaseBackoff   = 30 * time.Second
	patchReplayMaxBackoff    = time.Hour
	patchRejectedSuffix      = ".rejected"
	patchRejectedMaxAge      = 30 * 24 * time.Hour
	patchRejectedMaxRetained = 20
)

var (
	patchOutboxMu       sync.Mutex
	patchOutboxInflight = map[string]int{}
	patchOutboxNow      = time.Now
)

type patchReceipt struct {
	RunID       string          `json:"run_id"`
	Body        json.RawMessage `json:"body"`
	CreatedAt   time.Time       `json:"created_at,omitempty"`
	Attempts    int             `json:"attempts,omitempty"`
	NextAttempt time.Time       `json:"next_attempt,omitempty"`
}

type patchStatusError struct {
	what   string
	status int
	body   string
}

func (e *patchStatusError) Error() string {
	return fmt.Sprintf("%s request failed with status %d: %s", e.what, e.status, e.body)
}

func patchRejected(err error) bool {
	var se *patchStatusError
	if !errors.As(err, &se) {
		return false
	}
	switch se.status {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusGone, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return true
	}
	return false
}

func patchReplayBackoff(attempts int) time.Duration {
	if attempts < 1 {
		return 0
	}
	d := patchReplayBaseBackoff
	for i := 1; i < attempts; i++ {
		d *= 2
		if d >= patchReplayMaxBackoff {
			return patchReplayMaxBackoff
		}
	}
	return d
}

func terminalPatchStage(stage string) bool {
	switch stage {
	case "completed", "failed", "cancelled", "dry_run_completed":
		return true
	}
	return false
}

// errPatchDirRefused does not fail a result that the server has taken.
var errPatchDirRefused = errors.New("root does not keep patch results in a folder that is a link or that another account can change")

func (c *Client) patchOutboxDir() string {
	identity := sha256.Sum256([]byte(c.config.PatchmonServer + "\x00" + c.config.APIVersion + "\x00" + c.credentials.APIID))
	return filepath.Join(c.patchStateDir, fmt.Sprintf("%x", identity))
}

func patchReceiptName(runID string) string {
	return fmt.Sprintf("%x.json", sha256.Sum256([]byte(runID)))
}

func (c *Client) patchOutputURL(runID string) string {
	return fmt.Sprintf("%s/api/%s/patching/runs/%s/output", c.config.PatchmonServer, c.config.APIVersion, runID)
}

func patchBodyTooBig(err error) bool {
	var se *patchStatusError
	return errors.As(err, &se) && (se.status == http.StatusBadRequest || se.status == http.StatusRequestEntityTooLarge)
}

func withoutPatchItems(body json.RawMessage) (json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return body, false
	}
	if _, ok := m["items"]; !ok {
		return body, false
	}
	delete(m, "items")
	out, err := json.Marshal(m)
	if err != nil {
		return body, false
	}
	return out, true
}

func (c *Client) sendDurablePatchFinal(ctx context.Context, runID string, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	err = c.sendDurablePatchBody(ctx, runID, data)
	if patchBodyTooBig(err) {
		if stripped, ok := withoutPatchItems(data); ok {
			c.logger.WithError(err).Warn("Patch result with its items was refused; sending it without them")
			return c.sendDurablePatchBody(ctx, runID, stripped)
		}
	}
	return err
}

func (c *Client) sendDurablePatchBody(ctx context.Context, runID string, data json.RawMessage) error {
	raw, err := json.Marshal(patchReceipt{RunID: runID, Body: data, CreatedAt: patchOutboxNow().UTC()})
	if err != nil {
		return err
	}
	dir := c.patchOutboxDir()
	path := filepath.Join(dir, patchReceiptName(runID))

	patchOutboxMu.Lock()
	saveErr := c.checkPatchDir()
	if saveErr == nil {
		saveErr = writePatchReceipt(dir, path, raw)
	}
	if saveErr == nil {
		c.ForgetPatchRun(runID)
	}
	patchOutboxInflight[path]++
	patchOutboxMu.Unlock()

	postErr := c.postPatchJSON(ctx, c.patchOutputURL(runID), data, "patch output")

	patchOutboxMu.Lock()
	defer patchOutboxMu.Unlock()
	releasePatchInflight(path)
	if postErr != nil {
		if _, hasItems := withoutPatchItems(data); hasItems && patchBodyTooBig(postErr) {
			return errors.Join(saveErr, postErr)
		}
		if saveErr == nil && patchRejected(postErr) {
			if err := quarantineIfUnchanged(path, raw); err != nil {
				return errors.Join(postErr, err)
			}
		}
		return errors.Join(saveErr, postErr)
	}
	if errors.Is(saveErr, errPatchDirRefused) {
		return nil
	}
	if saveErr != nil {
		return saveErr
	}
	return removeIfUnchanged(path, raw)
}

func releasePatchInflight(path string) {
	if patchOutboxInflight[path] <= 1 {
		delete(patchOutboxInflight, path)
		return
	}
	patchOutboxInflight[path]--
}

func writePatchReceipt(dir, path string, data []byte) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create patch result outbox: %w", err)
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return err
	}
	name := f.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func receiptUnchanged(path string, raw []byte) (bool, error) {
	cur, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return bytes.Equal(cur, raw), nil
}

func removeIfUnchanged(path string, raw []byte) error {
	same, err := receiptUnchanged(path, raw)
	if err != nil || !same {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func quarantineIfUnchanged(path string, raw []byte) error {
	same, err := receiptUnchanged(path, raw)
	if err != nil || !same {
		return err
	}
	return quarantinePatchReceipt(path)
}

func quarantinePatchReceipt(path string) error {
	dest := path + patchRejectedSuffix
	if err := os.Rename(path, dest); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	now := patchOutboxNow()
	return os.Chtimes(dest, now, now)
}

func prunePatchRejected(dir string, entries []os.DirEntry, now time.Time) {
	type rejected struct {
		path string
		mod  time.Time
	}
	var kept []rejected
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), patchRejectedSuffix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if now.Sub(info.ModTime()) > patchRejectedMaxAge {
			_ = os.Remove(p)
			continue
		}
		kept = append(kept, rejected{p, info.ModTime()})
	}
	if len(kept) <= patchRejectedMaxRetained {
		return
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].mod.After(kept[j].mod) })
	for _, r := range kept[patchRejectedMaxRetained:] {
		_ = os.Remove(r.path)
	}
}

type pendingPatchReceipt struct {
	path    string
	raw     []byte
	receipt patchReceipt
}

func collectDuePatchReceipts(dir string, now time.Time) ([]pendingPatchReceipt, []error, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	prunePatchRejected(dir, entries, now)
	var due []pendingPatchReceipt
	var errs []error
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if patchOutboxInflight[path] > 0 {
			continue
		}
		info, statErr := entry.Info()
		if errors.Is(statErr, os.ErrNotExist) {
			continue
		}
		raw, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var receipt patchReceipt
		if err == nil {
			err = json.Unmarshal(raw, &receipt)
		}
		var body struct {
			Stage string `json:"stage"`
		}
		if err == nil {
			err = json.Unmarshal(receipt.Body, &body)
		}
		created := receipt.CreatedAt
		if created.IsZero() && statErr == nil {
			created = info.ModTime()
		}
		expired := !created.IsZero() && now.Sub(created) > patchReceiptMaxAge
		if err != nil || receipt.RunID == "" || entry.Name() != patchReceiptName(receipt.RunID) || !terminalPatchStage(body.Stage) {
			if expired {
				if qErr := quarantinePatchReceipt(path); qErr != nil {
					errs = append(errs, qErr)
				}
				continue
			}
			errs = append(errs, fmt.Errorf("invalid pending patch receipt %s", entry.Name()))
			continue
		}
		if expired {
			if qErr := quarantinePatchReceipt(path); qErr != nil {
				errs = append(errs, qErr)
				continue
			}
			errs = append(errs, fmt.Errorf("pending patch result for run %s expired undelivered", receipt.RunID))
			continue
		}
		if now.Before(receipt.NextAttempt) {
			continue
		}
		if receipt.CreatedAt.IsZero() {
			receipt.CreatedAt = created.UTC()
		}
		patchOutboxInflight[path]++
		due = append(due, pendingPatchReceipt{path: path, raw: raw, receipt: receipt})
	}
	return due, errs, nil
}

func settlePatchReplay(p pendingPatchReceipt, postErr error, now time.Time) (bool, error) {
	if postErr == nil {
		return true, removeIfUnchanged(p.path, p.raw)
	}
	if stripped, ok := withoutPatchItems(p.receipt.Body); ok && patchBodyTooBig(postErr) {
		same, err := receiptUnchanged(p.path, p.raw)
		if err != nil || !same {
			return false, errors.Join(postErr, err)
		}
		next := p.receipt
		next.Body = stripped
		raw, err := json.Marshal(next)
		if err != nil {
			return false, errors.Join(postErr, err)
		}
		return false, errors.Join(fmt.Errorf("patch result for run %s refused with its items, kept without them: %w", p.receipt.RunID, postErr), writePatchReceipt(filepath.Dir(p.path), p.path, raw))
	}
	if patchRejected(postErr) {
		if err := quarantineIfUnchanged(p.path, p.raw); err != nil {
			return false, errors.Join(postErr, err)
		}
		return false, fmt.Errorf("patch result for run %s rejected, moved aside: %w", p.receipt.RunID, postErr)
	}
	same, err := receiptUnchanged(p.path, p.raw)
	if err != nil || !same {
		return false, errors.Join(postErr, err)
	}
	next := p.receipt
	next.Attempts++
	next.NextAttempt = now.Add(patchReplayBackoff(next.Attempts)).UTC()
	raw, err := json.Marshal(next)
	if err != nil {
		return false, errors.Join(postErr, err)
	}
	return false, errors.Join(postErr, writePatchReceipt(filepath.Dir(p.path), p.path, raw))
}

// FlushPatchResults replays due terminal patch receipts and returns how many the server acknowledged.
func (c *Client) FlushPatchResults(ctx context.Context) (int, error) {
	// Quiet: this runs every 30 seconds, and LeftPatchRuns and NotePatchRun report it.
	if c.checkPatchDir() != nil {
		return 0, nil
	}
	dir := c.patchOutboxDir()
	now := patchOutboxNow()

	patchOutboxMu.Lock()
	due, errs, err := collectDuePatchReceipts(dir, now)
	patchOutboxMu.Unlock()
	if err != nil {
		return 0, err
	}
	defer func() {
		patchOutboxMu.Lock()
		for _, p := range due {
			releasePatchInflight(p.path)
		}
		patchOutboxMu.Unlock()
	}()

	sent := 0
	for _, p := range due {
		if err := ctx.Err(); err != nil {
			return sent, errors.Join(append(errs, err)...)
		}
		postErr := c.postPatchJSON(ctx, c.patchOutputURL(p.receipt.RunID), p.receipt.Body, "patch result replay")
		patchOutboxMu.Lock()
		ok, err := settlePatchReplay(p, postErr, patchOutboxNow())
		patchOutboxMu.Unlock()
		if err != nil {
			errs = append(errs, err)
		}
		if ok && err == nil {
			sent++
		}
	}
	return sent, errors.Join(errs...)
}
