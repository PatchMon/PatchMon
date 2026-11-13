package client

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Clients are also created for individual operations. Serialize their outbox
// access with the service's replay worker, including acknowledgement/removal.
var patchOutboxMu sync.Mutex

type patchReceipt struct {
	RunID string          `json:"run_id"`
	Body  json.RawMessage `json:"body"`
}

func terminalPatchStage(stage string) bool {
	switch stage {
	case "completed", "failed", "cancelled", "dry_run_completed":
		return true
	}
	return false
}

func (c *Client) patchOutboxDir() string {
	// Bind receipts to this server and enrollment, never to a replacement host.
	identity := sha256.Sum256([]byte(c.config.PatchmonServer + "\x00" + c.config.APIVersion + "\x00" + c.credentials.APIID))
	return filepath.Join(c.patchStateDir, fmt.Sprintf("%x", identity))
}

// sendDurablePatchFinal records a result BEFORE sending it. Only a confirmed
// HTTP acknowledgement removes the receipt. Replay reports results, never jobs.
func (c *Client) sendDurablePatchFinal(ctx context.Context, runID string, body any) error {
	patchOutboxMu.Lock()
	defer patchOutboxMu.Unlock()
	url := fmt.Sprintf("%s/api/%s/patching/runs/%s/output", c.config.PatchmonServer, c.config.APIVersion, runID)
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	receipt, err := json.Marshal(patchReceipt{RunID: runID, Body: data})
	if err != nil {
		return err
	}
	dir := c.patchOutboxDir()
	key := sha256.Sum256([]byte(runID))
	path := filepath.Join(dir, fmt.Sprintf("%x.json", key))
	saveErr := writePatchReceipt(dir, path, receipt)
	// Even a full/unwritable disk must not prevent a best-effort final report.
	if err := c.postPatchJSON(ctx, url, body, "patch output"); err != nil {
		return errors.Join(saveErr, err)
	}
	if saveErr != nil {
		return saveErr
	}
	return os.Remove(path)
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

// FlushPatchResults retries durable terminal receipts after reconnect/startup.
// Retain rejected receipts for operator inspection; never discard an unconfirmed
// result or turn it into another install. The caller bounds each pass by context.
func (c *Client) FlushPatchResults(ctx context.Context) (int, error) {
	patchOutboxMu.Lock()
	defer patchOutboxMu.Unlock()
	dir := c.patchOutboxDir()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	sent := 0
	var errs []error
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return sent, errors.Join(append(errs, err)...)
		}
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(path)
		var receipt patchReceipt
		if err == nil {
			err = json.Unmarshal(data, &receipt)
		}
		var body struct {
			Stage string `json:"stage"`
		}
		if err == nil {
			err = json.Unmarshal(receipt.Body, &body)
		}
		key := sha256.Sum256([]byte(receipt.RunID))
		if err != nil || receipt.RunID == "" || entry.Name() != fmt.Sprintf("%x.json", key) || !terminalPatchStage(body.Stage) {
			errs = append(errs, fmt.Errorf("invalid pending patch receipt %s", entry.Name()))
			continue
		}
		url := fmt.Sprintf("%s/api/%s/patching/runs/%s/output", c.config.PatchmonServer, c.config.APIVersion, receipt.RunID)
		if err = c.postPatchJSON(ctx, url, receipt.Body, "patch result replay"); err != nil {
			errs = append(errs, err)
			continue
		}
		if err = os.Remove(path); err != nil {
			errs = append(errs, err)
			continue
		}
		sent++
	}
	return sent, errors.Join(errs...)
}
