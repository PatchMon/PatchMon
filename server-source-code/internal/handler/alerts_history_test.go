package handler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

func TestAlertHistoryResponseSendsMetadataAsJSON(t *testing.T) {
	sam := "sam"
	first := "Sam"
	rows := []db.ListAlertHistoryByAlertIDRow{
		{ID: "h1", Action: "assigned", Metadata: []byte(`{"assigned_to":"sam","system_action":true}`)},
		{ID: "h2", Action: "acknowledged", UserID: &sam, UserIDVal: &sam, Username: &sam, FirstName: &first},
	}
	body, err := json.Marshal(alertHistoryResponse(rows))
	if err != nil {
		t.Fatal(err)
	}
	got := string(body)
	if !strings.Contains(got, `"metadata":{"assigned_to":"sam","system_action":true}`) {
		t.Fatalf("metadata must be a JSON object, not base64: %s", got)
	}
	if !strings.Contains(got, `"metadata":{}`) || !strings.Contains(got, `"first_name":"Sam"`) {
		t.Fatalf("empty metadata or user name missing: %s", got)
	}
}
