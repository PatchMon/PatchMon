package store

// MacOSPackageManager is the package_manager value the macOS agent reports.
const MacOSPackageManager = "macos"

// IsMacOSHost reports whether a host is a Mac, from its package manager or, before its first full report, its OS type.
func IsMacOSHost(packageManager *string, osType string) bool {
	return (packageManager != nil && *packageManager == MacOSPackageManager) || isMacOS(osType)
}
