//go:build !linux

package privileged

import (
	"errors"
	"net"
)

var errLinuxOnly = errors.New("the privileged helper runs on Linux only")

// SystemdListener is only available on Linux.
func SystemdListener() (net.Listener, error) {
	return nil, errLinuxOnly
}

// ListenUnix is only available on Linux.
func ListenUnix(string, string) (net.Listener, error) {
	return nil, errLinuxOnly
}
