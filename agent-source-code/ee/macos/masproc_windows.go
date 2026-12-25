package macos

import (
	"errors"
	"syscall"
)

func masSysProcAttr(ConsoleUser) (*syscall.SysProcAttr, error) {
	return nil, errors.New("mas runs on macOS only")
}
