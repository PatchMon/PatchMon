package docker

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverEndpoint(t *testing.T) {
	root := t.TempDir()
	alice := filepath.Join(root, "alice")
	bob := filepath.Join(root, "bob")
	sockets := map[string]bool{}
	isSocket := func(p string) bool { return sockets[p] }
	system := filepath.Join(root, "var-run-docker.sock")

	if _, ok := discoverEndpoint("", system, []string{alice, bob}, isSocket); ok {
		t.Fatal("nothing should be found")
	}

	ep, ok := discoverEndpoint("tcp://10.0.0.5:2376", system, nil, isSocket)
	if !ok || ep.Host != "tcp://10.0.0.5:2376" || ep.Runtime != RuntimeOther || ep.Socket != "" {
		t.Fatalf("DOCKER_HOST: %+v", ep)
	}

	orb := filepath.Join(bob, ".orbstack/run/docker.sock")
	sockets[orb] = true
	ep, ok = discoverEndpoint("", system, []string{alice, bob}, isSocket)
	if !ok || ep.Socket != orb || ep.Host != "unix://"+orb || ep.Runtime != RuntimeOrbStack {
		t.Fatalf("orbstack: %+v", ep)
	}

	desktop := filepath.Join(alice, ".docker/run/docker.sock")
	sockets[desktop] = true
	if ep, _ = discoverEndpoint("", system, []string{alice, bob}, isSocket); ep.Runtime != RuntimeDockerDesktop {
		t.Fatalf("console user's home must come first: %+v", ep)
	}

	sockets[system] = true
	if ep, _ = discoverEndpoint("", system, []string{alice, bob}, isSocket); ep.Socket != system {
		t.Fatalf("system socket must win over home sockets: %+v", ep)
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
