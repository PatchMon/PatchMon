package handler

import "testing"

func TestInferHostOS(t *testing.T) {
	tests := []struct {
		name             string
		expectedPlatform *string
		osType           string
		want             string
	}{
		{name: "expected platform windows", expectedPlatform: strPtr("windows"), want: "windows"},
		{name: "expected platform freebsd", expectedPlatform: strPtr("FreeBSD"), want: "freebsd"},
		{name: "expected platform pfsense", expectedPlatform: strPtr("pfSense"), want: "freebsd"},
		{name: "expected platform darwin", expectedPlatform: strPtr("darwin"), want: "darwin"},
		{name: "expected platform macos", expectedPlatform: strPtr("macOS"), want: "darwin"},
		{name: "expected platform linux", expectedPlatform: strPtr("linux"), want: "linux"},
		{name: "expected platform empty falls back to linux", expectedPlatform: strPtr(""), want: "linux"},
		{name: "expected platform wins over os type", expectedPlatform: strPtr("linux"), osType: "FreeBSD 14.4-RELEASE", want: "linux"},

		// The regression case: a FreeBSD host that reported its OS but has no
		// expected platform must not be treated as Linux, or it is served a
		// Linux agent binary it cannot execute.
		{name: "os type freebsd", osType: "FreeBSD 14.4-RELEASE", want: "freebsd"},
		{name: "os type pfsense", osType: "pfSense 2.7", want: "freebsd"},
		{name: "os type windows", osType: "Windows Server 2022", want: "windows"},
		{name: "os type macos", osType: "macOS", want: "darwin"},
		{name: "os type mac os x", osType: "Mac OS X", want: "darwin"},
		{name: "os type darwin", osType: "Darwin", want: "darwin"},
		{name: "os type debian", osType: "Debian GNU/Linux", want: "linux"},
		{name: "os type rocky", osType: "Rocky Linux", want: "linux"},

		{name: "nothing known defaults to linux", want: "linux"},

		// A freshly auto-enrolled host carries the literal string "unknown"
		// with no expected platform, so there is nothing to infer from and this
		// correctly yields linux. That is exactly why the enrolment script has
		// to send os= itself: inference cannot help on the one path where the
		// host has not reported anything yet.
		{name: "os type unknown yields no signal", osType: "unknown", want: "linux"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := inferHostOS(tt.expectedPlatform, tt.osType)
			if got != tt.want {
				t.Errorf("inferHostOS(%v, %q) = %q, want %q", tt.expectedPlatform, tt.osType, got, tt.want)
			}
		})
	}
}
