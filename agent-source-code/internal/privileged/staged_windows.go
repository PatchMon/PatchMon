//go:build windows

package privileged

import (
	"errors"
	"os"
)

// OpenStaged is only used by the Linux helper.
func OpenStaged(string, string, int) (*os.File, error) {
	return nil, errors.New("staged files are only used on Linux")
}
