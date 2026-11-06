//go:build windows

package config

import "os"

func fileOwnerUID(os.FileInfo) (int, int, bool) {
	return 0, 0, false
}

func preserveOwner(string, string) error {
	return nil
}
