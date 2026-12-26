package queue

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/gorilla/websocket"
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
