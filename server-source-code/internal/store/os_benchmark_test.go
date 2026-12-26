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
