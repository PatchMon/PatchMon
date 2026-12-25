package sshproxy

import "os"

func keepOwner(*os.File, os.FileInfo) error { return nil }
