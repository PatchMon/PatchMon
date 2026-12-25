package netguard

import (
	"net"
	"syscall"
	"time"
)

// Dialer refuses, at connect time, every address a webhook may not reach.
func Dialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return ErrBlockedAddress
		}
		if ip := net.ParseIP(host); ip == nil || ipBlocked(ip) {
			return ErrBlockedAddress
		}
		return nil
	}}
}
