package proxmox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		name, output string
		want         Product
		ok           bool
	}{
		{"ve", "pve-manager|ii |9.1.4\n", Product{VE, "9.1.4"}, true},
		{"ve 7 keeps its revision", "pve-manager|ii |7.4-17\n", Product{VE, "7.4-17"}, true},
		{"backup server", "proxmox-backup-server|ii |4.1.0-1\n", Product{BackupServer, "4.1.0"}, true},
		{"mail gateway", "pmg-api|ii |9.0.2\n", Product{MailGateway, "9.0.2"}, true},
		{"ve with backup server", "proxmox-backup-server|ii |4.1.0-1\npve-manager|ii |9.1.4\n", Product{VE, "9.1.4"}, true},
		{"held", "pve-manager|hi |9.1.4\n", Product{VE, "9.1.4"}, true},
		{"unpacked by an interrupted upgrade", "pve-manager|iU |9.1.4\n", Product{VE, "9.1.4"}, true},
		{"removed, config left", "pve-manager|rc |9.1.4\n", Product{}, false},
		{"known but not installed", "pve-manager|un |\n", Product{}, false},
		{"client only", "proxmox-backup-client|ii |4.1.0-1\n", Product{}, false},
		{"debian", "", Product{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := parse(c.output)
			if got != c.want || ok != c.ok {
				t.Fatalf("parse = %+v, %v; want %+v, %v", got, ok, c.want, c.ok)
			}
		})
	}
}

func TestDetectTellsAFailedCheckFromNoProduct(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	stub := func(body string) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "dpkg-query"), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir)
	}
	stub("exit 1\n")
	if _, ok, err := Detect(); ok || err != nil {
		t.Errorf("no product: ok %v, err %v", ok, err)
	}
	stub("echo 'pve-manager|ii |9.1.4'\nexit 1\n")
	if p, ok, err := Detect(); !ok || err != nil || p.Name != VE {
		t.Errorf("Proxmox VE: %+v, ok %v, err %v", p, ok, err)
	}
	stub("exit 2\n")
	if _, _, err := Detect(); err == nil {
		t.Error("a failed dpkg-query was read as no Proxmox product")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := dpkgQuery(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}
