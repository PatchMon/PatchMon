package store

import "slices"

// Scanner types that check the operating system, one per platform. They share the
// compliance_openscap_enabled toggle.
const (
	BenchmarkOpenSCAP = "openscap"
	BenchmarkMSCP     = "mscp"
	BenchmarkWindows  = "windows-baseline"
)

// Profile names of the Windows scanner: the one its results carry and the one of a running scan.
const (
	WindowsProfileName        = "Windows Server baseline (adapted from Microsoft Azure)"
	WindowsRunningProfileName = "Windows Baseline Scan"
)

// ScanProfileProblem explains why a submitted scan's profile name and type cannot be stored, or
// returns an empty string. Profile names are unique across types.
func ScanProfileProblem(name, profileType string) string {
	name, profileType = sanitizeText(name), sanitizeText(profileType)
	if profileType != "" && !slices.Contains(submittedTypes, profileType) {
		return "Unknown profile type"
	}
	if (profileType == BenchmarkWindows) != (name == WindowsProfileName) || name == WindowsRunningProfileName {
		return "The profile name does not belong to this profile type"
	}
	return ""
}

func isWindowsProfile(name string) bool {
	return name == WindowsProfileName || name == WindowsRunningProfileName
}

var submittedTypes = []string{BenchmarkOpenSCAP, "docker-bench", "oscap-docker", BenchmarkMSCP, BenchmarkWindows}

var scanTypes = []string{BenchmarkOpenSCAP, "docker-bench", BenchmarkMSCP, BenchmarkWindows}

// OSBenchmark returns the scanner type that checks this host's operating system.
func OSBenchmark(packageManager *string, osType string) string {
	switch {
	case IsMacOSHost(packageManager, osType):
		return BenchmarkMSCP
	case IsWindowsOSType(osType):
		return BenchmarkWindows
	}
	return BenchmarkOpenSCAP
}

func countByScanType() map[string]int {
	m := make(map[string]int, len(scanTypes))
	for _, t := range scanTypes {
		m[t] = 0
	}
	return m
}
