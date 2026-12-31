package patchfailure

import (
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		name, status, errMsg, output string
		cause, evidence              string
	}{
		{"dpkg interrupted", "failed", "exit status 100", "Reading package lists...\nE: dpkg was interrupted, you must manually run 'dpkg --configure -a' to correct the problem.\n",
			DpkgInterrupted, "E: dpkg was interrupted, you must manually run 'dpkg --configure -a' to correct the problem."},
		{"apt lock", "failed", "", "E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 1234 (unattended-upgr)",
			PackageManagerLocked, "E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 1234 (unattended-upgr)"},
		{"dpkg frontend lock", "failed", "", "E: Unable to acquire the dpkg frontend lock (/var/lib/dpkg/lock-frontend)", PackageManagerLocked, "E: Unable to acquire the dpkg frontend lock (/var/lib/dpkg/lock-frontend)"},
		{"dnf lock", "failed", "", "Waiting for process with pid 812 to finish.", PackageManagerLocked, "Waiting for process with pid 812 to finish."},
		{"yum lock", "failed", "", "Another app is currently holding the yum lock; waiting for it to exit...", PackageManagerLocked, "Another app is currently holding the yum lock; waiting for it to exit..."},
		{"pkg lock", "failed", "", "pkg: sqlite error while executing BEGIN IMMEDIATE TRANSACTION: database is locked", PackageManagerLocked, "pkg: sqlite error while executing BEGIN IMMEDIATE TRANSACTION: database is locked"},
		{"zypper lock", "failed", "", "System management is locked by the application with pid 99 (zypper).", PackageManagerLocked, "System management is locked by the application with pid 99 (zypper)."},
		{"dns", "failed", "", "Err:1 http://archive.ubuntu.com/ubuntu noble InRelease\n  Temporary failure resolving 'archive.ubuntu.com'\n", NetworkUnreachable, "Temporary failure resolving 'archive.ubuntu.com'"},
		{"dnf metadata", "failed", "", "Error: Failed to download metadata for repo 'baseos'", NetworkUnreachable, "Error: Failed to download metadata for repo 'baseos'"},
		{"curl", "failed", "", "Curl error (6): Couldn't resolve host name", NetworkUnreachable, "Curl error (6): Couldn't resolve host name"},
		{"mirrors", "failed", "", "All mirrors were tried", NetworkUnreachable, "All mirrors were tried"},
		{"disk", "failed", "", "dpkg: error: failed to write status database record about 'x' to '/var/lib/dpkg/status': No space left on device", DiskFull,
			"dpkg: error: failed to write status database record about 'x' to '/var/lib/dpkg/status': No space left on device"},
		{"apt space", "failed", "", "E: You don't have enough free space in /var/cache/apt/archives/.", DiskFull, "E: You don't have enough free space in /var/cache/apt/archives/."},
		{"held", "failed", "", "E: Unable to correct problems, you have held broken packages.", HeldPackages, "E: Unable to correct problems, you have held broken packages."},
		{"unmet", "failed", "", "The following packages have unmet dependencies:", HeldPackages, "The following packages have unmet dependencies:"},
		{"dnf solver", "failed", "", "Error: \n Problem: cannot install both foo-1 and foo-2", HeldPackages, "Problem: cannot install both foo-1 and foo-2"},
		{"nothing provides", "failed", "", " - nothing provides libbar needed by foo", HeldPackages, "- nothing provides libbar needed by foo"},
		{"pubkey", "failed", "", "W: GPG error: https://repo.example stable InRelease: The following signatures couldn't be verified because the public key is not available: NO_PUBKEY ABCD", RepoAuth,
			"W: GPG error: https://repo.example stable InRelease: The following signatures couldn't be verified because the public key is not available: NO_PUBKEY ABCD"},
		{"rpm gpg", "failed", "", "Package foo.rpm is not signed", RepoAuth, "Package foo.rpm is not signed"},
		{"401 beats fetch", "failed", "", "E: Failed to fetch https://repo.example/dists/x  401  Unauthorized", RepoAuth, "E: Failed to fetch https://repo.example/dists/x  401  Unauthorized"},
		{"403", "failed", "", "E: Failed to fetch https://repo.example/x  403  Forbidden [IP: 1.2.3.4 443]", RepoAuth, "E: Failed to fetch https://repo.example/x  403  Forbidden [IP: 1.2.3.4 443]"},
		{"postinst", "failed", "", "Setting up foo (1.2) ...\ndpkg: error processing package foo (--configure):\n installed foo package post-installation script subprocess returned error exit status 1\nErrors were encountered while processing:\n foo\n",
			InstallScriptFailed, "installed foo package post-installation script subprocess returned error exit status 1"},
		{"scriptlet", "failed", "", "warning: %post(foo-1.0-1.x86_64) scriptlet failed, exit status 1", InstallScriptFailed, "warning: %post(foo-1.0-1.x86_64) scriptlet failed, exit status 1"},
		{"last matching line wins", "failed", "", "W: Failed to fetch http://mirror/x  Could not resolve 'mirror'\nE: Could not get lock /var/lib/dpkg/lock\n", PackageManagerLocked, "E: Could not get lock /var/lib/dpkg/lock"},
		{"case insensitive", "failed", "", "NO SPACE LEFT ON DEVICE", DiskFull, "NO SPACE LEFT ON DEVICE"},
		{"error message checked", "failed", "apt-get: Temporary failure resolving 'deb.debian.org'", "nothing useful here", NetworkUnreachable, "apt-get: Temporary failure resolving 'deb.debian.org'"},
		{"output preferred over message", "failed", "No space left on device", "E: Could not get lock /x", PackageManagerLocked, "E: Could not get lock /x"},
		{"no snapshot", "failed", "The snapshot before patching could not be taken.", "", NoSnapshot, "The snapshot before patching could not be taken."},
		{"offline before it started", "failed", "The host's agent was offline when patching should have started.", "", WentOffline, "The host's agent was offline when patching should have started."},
		{"dnf4", "failed", "dnf upgrade --assumeno failed: exit status 1", "No match for argument: patchmon-no-such-package\nError: No packages marked for upgrade.\n", PackageNotFound, "No match for argument: patchmon-no-such-package"},
		{"dnf4 install", "failed", "", "No match for argument: nosuch\nError: Unable to find a match: nosuch", PackageNotFound, "Error: Unable to find a match: nosuch"},
		{"dnf quiet", "failed", "", "Error: No packages marked for upgrade.", PackageNotFound, "Error: No packages marked for upgrade."},
		{"dnf5", "failed", "", "Repositories loaded.\nFailed to resolve the transaction:\nNo match for argument: nosuch\nYou can try to add to command line:\n  --skip-unavailable to skip unavailable packages", PackageNotFound, "No match for argument: nosuch"},
		{"yum3", "failed", "", "No Match for argument: nosuch\nNo package nosuch available.\nNo packages marked for update", PackageNotFound, "No package nosuch available."},
		{"apt", "failed", "", "Reading state information...\nE: Unable to locate package no.such\nE: Couldn't find any package by glob 'no.such'\nE: Couldn't find any package by regex 'no.such'", PackageNotFound, "E: Unable to locate package no.such"},
		{"apt no candidate", "failed", "", "E: Package 'ruby-interpreter' has no installation candidate", PackageNotFound, "E: Package 'ruby-interpreter' has no installation candidate"},
		{"apt version", "failed", "", "E: Version '9.9.9' for 'bash' was not found", PackageNotFound, "E: Version '9.9.9' for 'bash' was not found"},
		{"zypper", "failed", "", "'nosuch' not found in package names. Trying capabilities.\nNo provider of 'nosuch' found.", PackageNotFound, "No provider of 'nosuch' found."},
		{"zypper in the error only", "failed", "zypper --dry-run failed: No provider of 'nosuch' found.", "Loading repository data...", PackageNotFound, "zypper --dry-run failed: No provider of 'nosuch' found."},
		{"apk", "failed", "", "ERROR: Package 'nosuch' not found", PackageNotFound, "ERROR: Package 'nosuch' not found"},
		{"apk solver", "failed", "", "ERROR: unable to select packages:\n  nosuch (no such package):\n    required by: world[nosuch]", PackageNotFound, "nosuch (no such package):"},
		{"pacman", "failed", "", "error: target not found: nosuch", PackageNotFound, "error: target not found: nosuch"},
		{"pkg", "failed", "", "pkg: No packages available to install matching 'nosuch' have been found in the repositories", PackageNotFound, "pkg: No packages available to install matching 'nosuch' have been found in the repositories"},
		{"not found because a repository is unreachable", "failed", "", "W: Failed to fetch http://deb.debian.org/debian/dists/bookworm/InRelease  Temporary failure resolving 'deb.debian.org'\nE: Unable to locate package nosuch", NetworkUnreachable,
			"W: Failed to fetch http://deb.debian.org/debian/dists/bookworm/InRelease  Temporary failure resolving 'deb.debian.org'"},
		{"not found, with the network error in the message", "failed", "curl error (7)", "No match for argument: nosuch", NetworkUnreachable, "curl error (7)"},
		{"not found next to held packages", "failed", "", "E: Unable to correct problems, you have held broken packages.\nE: Unable to locate package nosuch", HeldPackages, "E: Unable to correct problems, you have held broken packages."},
		{"apk conflict", "failed", "", "ERROR: unable to select packages:\n  busybox-1.37.0-r29:\n    breaks: world[busybox<1.0]", Unknown, ""},
		{"winget app of one user next to another failure", "failed", "1 of 2 failed: Foo (winget exited with an error)", "No package found matching input criteria.", Unknown, ""},
		{"unknown", "failed", "exit status 1", "something odd happened", Unknown, ""},
		{"timed out", "timed_out", "No progress from the agent for 30 minutes", "", TimedOut, "No progress from the agent for 30 minutes"},
		{"window closed", "timed_out", "The maintenance window closed before the run could start", "", WindowClosed, "The maintenance window closed before the run could start"},
		{"disconnected", "agent_disconnected", "Agent disconnected during the run", "", AgentDisconnected, "Agent disconnected during the run"},
		{"cut off", Interrupted, "The agent or the host stopped during this patch run", "E: Could not get lock", Interrupted, "The agent or the host stopped during this patch run"},
		{"cancelled", "cancelled", "Stopped by admin", "E: Could not get lock", Cancelled, "Stopped by admin"},
		{"cancelled without message", "cancelled", "", "", Cancelled, ""},
		{"completed", "completed", "", "No space left on device", "", ""},
		{"pending", "pending_approval", "", "", "", ""},
		{"declined", "declined", "", "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cause, evidence := Classify(c.status, c.errMsg, c.output)
			if cause != c.cause || evidence != c.evidence {
				t.Fatalf("Classify = (%q, %q), want (%q, %q)", cause, evidence, c.cause, c.evidence)
			}
		})
	}
}

func TestClassifyEvidenceIsCapped(t *testing.T) {
	line := "E: Could not get lock " + strings.Repeat("é", 400)
	_, evidence := Classify("failed", "", line)
	if n := len([]rune(evidence)); n != maxEvidenceRunes {
		t.Fatalf("evidence is %d runes, want %d", n, maxEvidenceRunes)
	}
}
