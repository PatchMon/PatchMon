//go:build windows

package commands

import "os"

func logDirForeignOwned(string) bool { return false }

func logFileUnsafe(string) bool { return false }

func openOwnedNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag, perm)
}

func ownedRegularFile(os.FileInfo) bool { return true }
