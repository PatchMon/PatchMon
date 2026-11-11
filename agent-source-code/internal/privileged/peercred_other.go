//go:build !linux

package privileged

import (
	"errors"
	"net"
)

func peerUID(net.Conn) (uint32, error) {
	return 0, errors.New("peer credentials are only checked on Linux")
}
