package queue

import (
	"context"
	"errors"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

// TestJobsWithACloudRegistry pins which database PatchMon Cloud gives a job.
func TestJobsWithACloudRegistry(t *testing.T) {
	pc, db1, db2 := aliasPoolCache(t, "patch.customer.test")
	def := &database.DB{}
	type run struct {
		db         *database.DB
		host, name string
	}
	var ran *run
	mux := Mux(MuxOpts{DB: def, PoolCache: pc, PolicySweep: func(ctx context.Context, d *database.DB, contextHost, _ string) error {
		ran = &run{d, contextHost, hostctx.TenantHostKey(ctx)}
		return nil
	}})
	for _, tc := range []struct {
		host    string
		want    run
		refused bool
	}{
		{"", run{def, "", ""}, false},
		{"ctx1.example.test", run{db1, "ctx1.example.test", "ctx1.example.test"}, false},
		{"patch.customer.test", run{db1, "ctx1.example.test", "ctx1.example.test"}, false},
		{"CTX2.example.test", run{db2, "CTX2.example.test", "CTX2.example.test"}, false},
		{"patch.example.test", run{}, true},
		{"ctx1.example.test:443", run{}, true},
		{"192.168.1.10:3000", run{}, true},
	} {
		t.Run(tc.host, func(t *testing.T) {
			ran = nil
			task, err := NewPolicySchedulerHostTask(tc.host, "h1")
			if err != nil {
				t.Fatal(err)
			}
			err = mux.ProcessTask(context.Background(), task)
			if tc.refused {
				if ran != nil || !errors.Is(err, asynq.SkipRetry) || !strings.Contains(err.Error(), "no database registered") {
					t.Fatalf("ran %+v, err %v", ran, err)
				}
				return
			}
			if err != nil || ran == nil || *ran != tc.want {
				t.Fatalf("ran %+v, err %v", ran, err)
			}
		})
	}
}
