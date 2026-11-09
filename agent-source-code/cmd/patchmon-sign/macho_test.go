package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type testSeg struct {
	name                              string
	vmaddr, vmsize, fileoff, filesize uint64
	prot                              uint32
}

func buildMachO(cpu uint32, segs []testSeg, sig [2]uint32, withSig bool, size int) []byte {
	le := binary.LittleEndian
	var cmds []byte
	n := 0
	for _, s := range segs {
		c := make([]byte, 72)
		le.PutUint32(c, lcSegment64)
		le.PutUint32(c[4:], 72)
		copy(c[8:24], s.name)
		le.PutUint64(c[24:], s.vmaddr)
		le.PutUint64(c[32:], s.vmsize)
		le.PutUint64(c[40:], s.fileoff)
		le.PutUint64(c[48:], s.filesize)
		le.PutUint32(c[56:], s.prot)
		le.PutUint32(c[60:], s.prot)
		cmds = append(cmds, c...)
		n++
	}
	if withSig {
		c := make([]byte, 16)
		le.PutUint32(c, lcCodeSignature)
		le.PutUint32(c[4:], 16)
		le.PutUint32(c[8:], sig[0])
		le.PutUint32(c[12:], sig[1])
		cmds = append(cmds, c...)
		n++
	}
	out := make([]byte, size)
	le.PutUint32(out, machoMagic64)
	le.PutUint32(out[4:], cpu)
	le.PutUint32(out[12:], machoExecute)
	le.PutUint32(out[16:], uint32(n))
	le.PutUint32(out[20:], uint32(len(cmds)))
	copy(out[32:], cmds)
	for i := 32 + len(cmds); i < 0x4000; i++ {
		out[i] = byte(i)
	}
	return out
}

func testSegs(linkeditVM, linkeditFile uint64) []testSeg {
	return []testSeg{
		{"__PAGEZERO", 0, 0x100000000, 0, 0, 0},
		{"__TEXT", 0x100000000, 0x4000, 0, 0x4000, 5},
		{"__LINKEDIT", 0x100004000, linkeditVM, 0x4000, linkeditFile, vmProtRead},
	}
}

func writeCompareFiles(t *testing.T, signed, ci, local []byte) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i, b := range [][]byte{signed, ci, local} {
		p := filepath.Join(dir, []string{"signed", "ci", "local"}[i])
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

func TestDarwinCompare(t *testing.T) {
	const stripped = 0x4000 + 0x800
	ci := buildMachO(machoCPUARM64, testSegs(0x8000, 0x800), [2]uint32{}, false, stripped)
	local := buildMachO(machoCPUARM64, testSegs(0x4000, 0x800), [2]uint32{}, false, stripped)
	signedSize := stripped + 0x5000
	good := buildMachO(machoCPUARM64, testSegs(0x8000, 0x5800), [2]uint32{stripped, 0x5000}, true, signedSize)

	cases := []struct {
		name          string
		signed, local []byte
		arch, want    string
	}{
		{"only the vmsize differs", good, local, "arm64", ""},
		{"wrong architecture", good, local, "x86_64", "CPU type"},
		{"code differs", good, func() []byte { b := clone(local); b[0x3000]++; return b }(), "arm64", "differ beyond"},
		{"vmsize not page rounded", buildMachO(machoCPUARM64, testSegs(0xc000, 0x5800), [2]uint32{stripped, 0x5000}, true, signedSize), local, "arm64", "rounded up"},
		{"writable linkedit", func() []byte {
			s := testSegs(0x8000, 0x5800)
			s[2].prot = 3
			return buildMachO(machoCPUARM64, s, [2]uint32{stripped, 0x5000}, true, signedSize)
		}(), local, "arm64", "read-only"},
		{"linkedit not last", func() []byte {
			s := testSegs(0x8000, 0x5800)
			s = append(s, testSeg{"__DATA", 0x200000000, 0x4000, 0x4000, 0, 3})
			return buildMachO(machoCPUARM64, s, [2]uint32{stripped, 0x5000}, true, signedSize)
		}(), local, "arm64", "not __LINKEDIT"},
		{"bytes after the signature", buildMachO(machoCPUARM64, testSegs(0x8000, 0x5800), [2]uint32{stripped, 0x5000}, true, signedSize+16), local, "arm64", "end of the file"},
		{"signature short of the end", buildMachO(machoCPUARM64, testSegs(0x8000, 0x5800), [2]uint32{stripped, 0x4000}, true, signedSize), local, "arm64", "end of __LINKEDIT"},
		{"no signature", buildMachO(machoCPUARM64, testSegs(0x8000, 0x5800), [2]uint32{}, false, signedSize), local, "arm64", "code signature commands"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := darwinCompare(append([]string{tc.arch}, writeCompareFiles(t, tc.signed, ci, tc.local)...))
			if tc.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

func clone(b []byte) []byte { return append([]byte(nil), b...) }
