package commands

import (
	"math/rand/v2"
	"time"
)

// WebSocket reconnect timing: the ceiling starts at wsBackoffBase, doubles
// after each failed dial up to wsBackoffMax, and returns to wsBackoffBase once
// a session is established.
var (
	wsBackoffBase  = time.Second
	wsBackoffMax   = 30 * time.Second
	wsBackoffFloor = 100 * time.Millisecond
)

func nextWSBackoff(ceiling time.Duration) time.Duration {
	return min(ceiling*2, wsBackoffMax)
}

// wsReconnectDelay picks the wait uniformly between wsBackoffFloor and the ceiling,
// so agents that lost the server at the same moment do not redial together.
func wsReconnectDelay(ceiling time.Duration) time.Duration {
	ceiling = min(ceiling, wsBackoffMax)
	if ceiling <= wsBackoffFloor {
		return wsBackoffFloor
	}
	return wsBackoffFloor + rand.N(ceiling-wsBackoffFloor+1)
}
