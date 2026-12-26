package store

// Scanner types that check the operating system, one per platform. They share the
// compliance_openscap_enabled toggle.
const (
	BenchmarkOpenSCAP = "openscap"
	BenchmarkMSCP     = "mscp"
	BenchmarkWindows  = "windows-baseline"
)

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
