package client

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"

	"patchmon-agent/internal/procgroup"
	"patchmon-agent/internal/vulninv"
)

// VulnInventoryError is a non-200 answer to a vuln inventory upload.
type VulnInventoryError struct {
	Status int
	Body   string
}

func (e *VulnInventoryError) Error() string {
	return fmt.Sprintf("vuln inventory upload failed with status %d: %s", e.Status, e.Body)
}

// SendVulnInventory posts the gzip-compressed inventory to /hosts/vuln-inventory.
func (c *Client) SendVulnInventory(ctx context.Context, inv *vulninv.Inventory) error {
	if agentStopping() {
		return procgroup.ErrStopping
	}
	url := fmt.Sprintf("%s/api/%s/hosts/vuln-inventory", c.config.PatchmonServer, c.config.APIVersion)
	raw, err := json.Marshal(inv)
	if err != nil {
		return err
	}
	var body bytes.Buffer
	zw := gzip.NewWriter(&body)
	if _, err := zw.Write(raw); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	resp, err := c.client.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("Content-Encoding", "gzip").
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetBody(body.Bytes()).
		Post(url)
	if err != nil {
		return fmt.Errorf("vuln inventory request failed: %w", err)
	}
	if resp.StatusCode() < 200 || resp.StatusCode() > 299 {
		return &VulnInventoryError{Status: resp.StatusCode(), Body: truncateResponse(resp.String(), 200)}
	}
	return nil
}
