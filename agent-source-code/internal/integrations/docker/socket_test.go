//go:build !windows

package docker

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverEndpoint(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "alice")
	system := filepath.Join(root, "var-run-docker.sock")
	sockets := map[string]bool{}
	isSocket := func(p string) bool { return sockets[p] }

	if _, ok := discoverEndpoint("", system, home, isSocket, isSocket); ok {
		t.Fatal("nothing should be found")
	}

	ep, ok := discoverEndpoint("tcp://10.0.0.5:2376", system, "", isSocket, isSocket)
	if !ok || ep.Host != "tcp://10.0.0.5:2376" || ep.Runtime != RuntimeOther || ep.Socket != "" {
		t.Fatalf("DOCKER_HOST: %+v", ep)
	}

	orb := filepath.Join(home, ".orbstack/run/docker.sock")
	sockets[orb] = true
	ep, ok = discoverEndpoint("", system, home, isSocket, isSocket)
	if !ok || ep.Socket != orb || ep.Host != "unix://"+orb || ep.Runtime != RuntimeOrbStack {
		t.Fatalf("orbstack: %+v", ep)
	}
	if _, ok := discoverEndpoint("", system, "", isSocket, isSocket); ok {
		t.Fatal("without a console user only DOCKER_HOST and the system socket count")
	}
	never := func(string) bool { return false }
	if _, ok := discoverEndpoint("", system, home, isSocket, never); ok {
		t.Fatal("an untrusted home socket must be ignored")
	}

	sockets[system] = true
	if ep, _ = discoverEndpoint("", system, home, isSocket, never); ep.Socket != system {
		t.Fatalf("system socket must win: %+v", ep)
	}
}

func TestHomeSocketsColimaProfiles(t *testing.T) {
	home := t.TempDir()
	for _, p := range []string{"default", "work"} {
		dir := filepath.Join(home, ".colima", p)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "docker.sock"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	paths := homeSockets(home)
	want := filepath.Join(home, ".colima/work/docker.sock")
	if paths[len(paths)-1] != want {
		t.Fatalf("colima profile missing: %v", paths)
	}
	for _, p := range paths[:len(paths)-1] {
		if p == want {
			t.Fatal("profile listed twice")
		}
	}
	if runtimeForSocket(want) != RuntimeColima || runtimeForSocket(filepath.Join(home, ".rd/docker.sock")) != RuntimeRancher {
		t.Error("runtime classification")
	}
}

func TestRuntimeFollowsSymlink(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, ".docker", "run", "docker.sock")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "docker.sock")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	if got := runtimeForSocket(link); got != RuntimeDockerDesktop {
		t.Errorf("got %q", got)
	}
}
