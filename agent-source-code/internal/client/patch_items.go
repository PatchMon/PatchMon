package client

import (
	"encoding/json"
	"sync"

	"patchmon-agent/pkg/models"
)

const (
	patchFinalItemsMaxBytes  = 256 << 10
	patchFinalItemMessageCap = 256
	patchFinalItemsMaxPerRun = 500
)

var (
	patchItemsMu sync.Mutex
	patchItems   = map[string][]models.PatchRunItem{}
)

func rememberPatchItems(runID string, items []models.PatchRunItem) {
	patchItemsMu.Lock()
	defer patchItemsMu.Unlock()
	cur := patchItems[runID]
	for _, it := range items {
		replaced := false
		for i := range cur {
			if cur[i].Kind == it.Kind && cur[i].ID == it.ID {
				cur[i] = it
				replaced = true
				break
			}
		}
		if !replaced && len(cur) < patchFinalItemsMaxPerRun {
			cur = append(cur, it)
		}
	}
	patchItems[runID] = cur
}

func takePatchItems(runID string) []models.PatchRunItem {
	patchItemsMu.Lock()
	defer patchItemsMu.Unlock()
	items := patchItems[runID]
	delete(patchItems, runID)
	return items
}

func itemsForFinal(items []models.PatchRunItem) []models.PatchRunItem {
	if len(items) == 0 || itemsSize(items) <= patchFinalItemsMaxBytes {
		return items
	}
	trimmed := make([]models.PatchRunItem, len(items))
	for i, it := range items {
		if r := []rune(it.Message); len(r) > patchFinalItemMessageCap {
			it.Message = string(r[:patchFinalItemMessageCap])
		}
		trimmed[i] = it
	}
	if itemsSize(trimmed) <= patchFinalItemsMaxBytes {
		return trimmed
	}
	return nil
}

func itemsSize(items []models.PatchRunItem) int {
	b, err := json.Marshal(items)
	if err != nil {
		return patchFinalItemsMaxBytes + 1
	}
	return len(b)
}
