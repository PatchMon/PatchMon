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
	// wsStableSession is how long a session must last before the backoff resets.
	wsStableSession = 30 * time.Second
)

func nextWSBackoff(ceiling time.Duration) time.Duration {
	return min(ceiling*2, wsBackoffMax)
}

// wsReconnectCeiling returns the ceiling for this wait and the next one. Only a
// session that lasted wsStableSession resets the backoff, so a server that
// accepts and then drops connections does not get redialled every second.
func wsReconnectCeiling(prev time.Duration, connected bool, lasted time.Duration) (time.Duration, time.Duration) {
	if connected && lasted >= wsStableSession {
		return wsBackoffBase, wsBackoffBase
	}
	return prev, nextWSBackoff(prev)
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

const wsLicenceHoldPoll = 30 * time.Second

func waitOutLicenceHold(remaining func() time.Duration, sleep func(time.Duration)) {
	for wait := remaining(); wait > 0; wait = remaining() {
		sleep(min(wait, wsLicenceHoldPoll))
	}
}
