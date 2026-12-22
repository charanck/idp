package http

import "time"

// SetSSEHeartbeatInterval lets external tests shorten the heartbeat; it
// returns a func restoring the previous value.
func SetSSEHeartbeatInterval(d time.Duration) (restore func()) {
	prev := sseHeartbeatInterval
	sseHeartbeatInterval = d
	return func() { sseHeartbeatInterval = prev }
}
