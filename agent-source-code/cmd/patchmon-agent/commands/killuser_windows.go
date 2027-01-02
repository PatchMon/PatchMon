package commands

import "errors"

var errKillUserUnsupported = errors.New("stopping another user's processes is not supported on Windows")

func killUserProcesses(uint32) error { return errKillUserUnsupported }

func killAllAsSelf() error { return errKillUserUnsupported }
