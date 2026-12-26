package queue

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
)

func TestASendToAnAgentThatStopsReadingEnds(t *testing.T) {
	prev := taskSendTimeout
	taskSendTimeout = 300 * time.Millisecond
	t.Cleanup(func() { taskSendTimeout = prev })

	quit := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		<-quit
		_ = conn.Close()
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(quit) })

	big := strings.Repeat("x", 16<<20)
	for name, send := range map[string]func(reg *agentregistry.Registry, api string) error{
		"JSON": func(reg *agentregistry.Registry, api string) error { return sendJSONInTaskScope(reg, api, "", big) },
		"message": func(reg *agentregistry.Registry, api string) error {
			return sendMessageInTaskScope(reg, api, "", websocket.TextMessage, []byte(big))
		},
	} {
		t.Run(name, func(t *testing.T) {
			conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			reg := agentregistry.New()
			reg.Register(name, false, "")
			reg.SetConnection(name, conn)
			result := make(chan error, 1)
			go func() { result <- send(reg, name) }()
			select {
			case err := <-result:
				if err == nil {
					t.Error("the send succeeded although the agent reads nothing")
				}
			case <-time.After(3 * time.Second):
				t.Error("the send still holds its worker after 3 seconds")
			}
			_ = conn.Close()
		})
	}
}

func shortSends(t *testing.T) {
	t.Helper()
	prev := taskSendTimeout
	taskSendTimeout = 200 * time.Millisecond
	t.Cleanup(func() { taskSendTimeout = prev })
}

// stallAgent connects an agent that reads nothing while a terminal's write to it blocks.
func stallAgent(t *testing.T, reg *agentregistry.Registry, api string) {
	t.Helper()
	quit := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		<-quit
		_ = c.Close()
	}))
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	reg.Register(api, false, "")
	reg.SetConnection(api, conn)
	go func() { _ = reg.SendMessage(api, websocket.TextMessage, make([]byte, 16<<20)) }()
	t.Cleanup(func() { close(quit); _ = conn.Close(); srv.Close() })
	time.Sleep(50 * time.Millisecond)
}

func TestACommandForAStalledAgentEndsAsFailed(t *testing.T) {
	shortSends(t)
	f := newDeadlineFixture(t)
	mr, client, inspector := newMiniredisClient(t)
	hostID, _ := f.run(nil, nil)
	quietWorkers(t, mr.Addr(), Mux(MuxOpts{Registry: f.reg, DB: f.d, QueueClient: client, Log: discardLog()}))
	report, _ := NewReportNowTask(hostID, "")
	docker, _ := NewDockerInventoryRefreshTask(hostID, "")
	for name, task := range map[string]*asynq.Task{"report": report, "docker": docker} {
		stallAgent(t, f.reg, hostID)
		info, err := client.Enqueue(task)
		if err != nil {
			t.Fatal(err)
		}
		var status, msg string
		waitFor(t, name+" to end", func() bool {
			_ = f.d.RawQueryRow(f.ctx, `SELECT status, COALESCE(error_message, '') FROM job_history WHERE job_id = $1`, info.ID).Scan(&status, &msg)
			return status != "" && status != "active"
		})
		if status != "failed" || msg != agentStalledMessage {
			t.Errorf("%s: %s %q", name, status, msg)
		}
	}
	waitFor(t, "the queue to empty", func() bool {
		q, err := inspector.GetQueueInfo(QueueAgentCommands)
		return err == nil && q.Size == 0
	})
}

func TestAPatchRunForAStalledAgentWaitsForTheAgent(t *testing.T) {
	shortSends(t)
	f := newDeadlineFixture(t)
	_, client, inspector := newMiniredisClient(t)
	f.h.queueClient = client
	hostID, runID := f.run(nil, nil)
	stallAgent(t, f.reg, hostID)
	f.process(hostID, runID)
	if status, _ := f.status(runID); status != "queued" {
		t.Errorf("run is %s, want queued", status)
	}
	tasks, err := inspector.ListScheduledTasks(QueuePatching)
	if err != nil || len(tasks) != 1 || time.Until(tasks[0].NextProcessAt) < 4*time.Minute {
		t.Errorf("next try %+v (%v), want one in 5 minutes", tasks, err)
	}
}
