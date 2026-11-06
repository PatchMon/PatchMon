//go:build windows

package config

import (
	"os"

	"github.com/spf13/viper"
)

func fileOwnerUID(os.FileInfo) (int, int, bool) {
	return 0, 0, false
}

func preserveOwner(string, string) error {
	return nil
}

func privsepHost() bool {
	return false
}

func readConfigNoFollow(v *viper.Viper, _ string) error {
	return v.ReadInConfig()
}
