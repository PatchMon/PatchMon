package store

import "testing"

func TestOSBenchmark(t *testing.T) {
	macos, apt := MacOSPackageManager, "apt"
	for _, tc := range []struct {
		pm     *string
		osType string
		want   string
	}{
		{nil, "Windows Server 2022", BenchmarkWindows},
		{nil, "windows", BenchmarkWindows},
		{&macos, "", BenchmarkMSCP},
		{nil, "darwin", BenchmarkMSCP},
		{&apt, "Ubuntu", BenchmarkOpenSCAP},
		{nil, "FreeBSD", BenchmarkOpenSCAP},
		{nil, "", BenchmarkOpenSCAP},
	} {
		if got := OSBenchmark(tc.pm, tc.osType); got != tc.want {
			t.Errorf("%q: got %s, want %s", tc.osType, got, tc.want)
		}
		if !IsOSBenchmarkProfileType(OSBenchmark(tc.pm, tc.osType)) {
			t.Errorf("%q: not governed by the benchmark toggle", tc.osType)
		}
	}
}

func TestScanProfileProblem(t *testing.T) {
	for _, tc := range []struct {
		name, profileType string
		ok                bool
	}{
		{"level1_server", "openscap", true},
		{"level1_server", "", true},
		{"Docker Bench for Security", "docker-bench", true},
		{"Docker image scan", "oscap-docker", true},
		{"CIS Level 1 (via NIST mSCP mapping)", "mscp", true},
		{WindowsProfileName, BenchmarkWindows, true},
		{WindowsProfileName, "docker-bench", false},
		{WindowsProfileName, "", false},
		{WindowsRunningProfileName, BenchmarkWindows, false},
		{WindowsRunningProfileName, "openscap", false},
		{WindowsProfileName + "\x00", "docker-bench", false},
		{WindowsRunningProfileName + "\x00", "docker-bench", false},
		{"level1_server", BenchmarkWindows, false},
		{"anything", "__proto__", false},
		{"anything", "all", false},
	} {
		if got := ScanProfileProblem(tc.name, tc.profileType); (got == "") != tc.ok {
			t.Errorf("%q as %q: got %q", tc.name, tc.profileType, got)
		}
	}
}
