package handler

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
)

const (
	upgradeNotePageLimit  = 100
	upgradeNoteExportPage = 5000
)

var upgradeNoteKinds = []string{"multi_group", "legacy_integrations", "patch_exclusion", "delay_missing", "start_changed"}

func refusedNoteKind(w http.ResponseWriter, kind string) bool {
	if slices.Contains(upgradeNoteKinds, kind) {
		return false
	}
	last := len(upgradeNoteKinds) - 1
	writeValidation(w, []policy.FieldError{{Field: "kind", Message: "must be " + strings.Join(upgradeNoteKinds[:last], ", ") + " or " + upgradeNoteKinds[last]}})
	return true
}

// ListUpgradeNoteGroups handles GET /policies/upgrade-notes/groups?kind=: the open notes of one kind, one row per change.
func (h *PoliciesHandler) ListUpgradeNoteGroups(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if refusedNoteKind(w, kind) {
		return
	}
	limit, offset := max(1, pageLimit(r, upgradeNotePageLimit)), clampOffset(parseIntQuery(r, "offset", 0))
	rows, err := h.store.UpgradeNoteGroups(r.Context(), kind, limit, offset)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	total := 0
	out := make([]map[string]any, len(rows))
	for i, g := range rows {
		total = int(g.Total)
		out[i] = map[string]any{"key": g.GroupKey, "policy_id": g.PolicyID, "policy_name": g.PolicyName, "legacy_timing_kept": g.LegacyTimingKept,
			"outcome": g.Outcome, "old_start": rawOrNil(g.OldStart), "new_start": rawOrNil(g.NewStart), "hosts": g.Hosts}
	}
	JSON(w, http.StatusOK, map[string]any{"groups": out, "total": total, "limit": limit, "offset": offset})
}

// ListUpgradeNoteHosts handles GET /policies/upgrade-notes/hosts?kind=&group=&search=: the hosts behind one group.
func (h *PoliciesHandler) ListUpgradeNoteHosts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	if refusedNoteKind(w, kind) {
		return
	}
	search, ok := guestSearch(w, r)
	if !ok {
		return
	}
	limit, offset := max(1, pageLimit(r, upgradeNotePageLimit)), clampOffset(parseIntQuery(r, "offset", 0))
	rows, err := h.store.UpgradeNoteHosts(r.Context(), kind, strings.ToValidUTF8(strings.ReplaceAll(q.Get("group"), "\x00", ""), ""), search, limit, offset)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	total := 0
	out := make([]map[string]any, len(rows))
	for i, n := range rows {
		total = int(n.Total)
		out[i] = map[string]any{"id": n.ID, "host_id": n.HostID, "friendly_name": n.FriendlyName}
	}
	JSON(w, http.StatusOK, map[string]any{"hosts": out, "total": total, "limit": limit, "offset": offset})
}

// ExportUpgradeNotes handles GET /policies/upgrade-notes.csv?kind=: every open note of one kind.
func (h *PoliciesHandler) ExportUpgradeNotes(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if refusedNoteKind(w, kind) {
		return
	}
	var file bytes.Buffer
	file.WriteString("\ufeff")
	out := csv.NewWriter(&file)
	out.UseCRLF = true
	_ = out.Write([]string{"host", "host_id", "policy", "before", "now", "outcome", "old_timing_kept"})
	for after := ""; ; {
		rows, err := h.store.ExportUpgradeNotes(r.Context(), kind, after, upgradeNoteExportPage)
		if err != nil {
			h.writeStoreError(w, err)
			return
		}
		for _, n := range rows {
			after = n.HostID
			_ = out.Write([]string{csvText(n.FriendlyName), csvText(n.HostID), csvText(n.PolicyName), startText(n.OldStart), startText(n.NewStart),
				csvText(stringPtrValue(n.Outcome)), strconv.FormatBool(n.LegacyTimingKept)})
		}
		if len(rows) < upgradeNoteExportPage {
			break
		}
	}
	out.Flush()
	if err := out.Error(); err != nil {
		h.writeStoreError(w, err)
		return
	}
	head := w.Header()
	head.Set("Content-Type", "text/csv; charset=utf-8")
	head.Set("Content-Disposition", `attachment; filename="patchmon-`+strings.ReplaceAll(kind, "_", "-")+"-"+time.Now().UTC().Format(time.DateOnly)+`.csv"`)
	head.Set("Cache-Control", "no-store")
	head.Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(file.Bytes())
}

var formulaAfterSemicolon = regexp.MustCompile(`(;[\s"']*)([=+\-@])`)

// csvText keeps a spreadsheet from running a name as a formula, also one that splits lines at semicolons.
func csvText(s string) string {
	s = formulaAfterSemicolon.ReplaceAllString(s, "$1'$2")
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func startText(raw []byte) string {
	var s struct {
		Start    string `json:"start"`
		Minutes  int    `json:"minutes"`
		Time     string `json:"time"`
		Timezone string `json:"timezone"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return ""
	}
	switch s.Start {
	case "delayed":
		return fmt.Sprintf("%d minutes after someone starts them", s.Minutes)
	case "fixed_time":
		if s.Timezone == "" {
			s.Timezone = "organisation time zone"
		}
		return s.Time + " (" + csvText(s.Timezone) + ")"
	}
	return s.Start
}
