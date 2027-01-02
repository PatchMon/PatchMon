package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

const (
	machoMagic64      = 0xfeedfacf
	machoExecute      = 2
	lcSegment64       = 0x19
	lcCodeSignature   = 0x1d
	machoCPUAMD64     = 0x01000007
	machoCPUARM64     = 0x0100000c
	vmProtRead        = 1
	linkeditVMSizeOff = 32
)

type machoSegment struct {
	name                              string
	cmdOff                            int
	vmaddr, vmsize, fileoff, filesize uint64
	maxprot, initprot                 uint32
}

type machoFile struct {
	data     []byte
	segments []machoSegment
	sigs     [][2]uint64
}

func parseMachO(data []byte, cpu uint32) (*machoFile, error) {
	le := binary.LittleEndian
	if len(data) < 32 || le.Uint32(data) != machoMagic64 {
		return nil, errors.New("not a 64-bit little-endian Mach-O file")
	}
	if le.Uint32(data[4:]) != cpu {
		return nil, fmt.Errorf("CPU type %#x, want %#x", le.Uint32(data[4:]), cpu)
	}
	if le.Uint32(data[12:]) != machoExecute {
		return nil, errors.New("not a Mach-O executable")
	}
	ncmds, sizeofcmds := le.Uint32(data[16:]), uint64(le.Uint32(data[20:]))
	if 32+sizeofcmds > uint64(len(data)) {
		return nil, errors.New("load commands run past the end of the file")
	}
	m := &machoFile{data: data}
	off, end := uint64(32), 32+sizeofcmds
	for i := uint32(0); i < ncmds; i++ {
		if off+8 > end {
			return nil, errors.New("load commands run past sizeofcmds")
		}
		cmd, size := le.Uint32(data[off:]), uint64(le.Uint32(data[off+4:]))
		if size < 8 || size%8 != 0 || off+size > end {
			return nil, fmt.Errorf("load command %d has an invalid size", i)
		}
		c := data[off : off+size]
		switch cmd {
		case lcSegment64:
			if size < 72 {
				return nil, fmt.Errorf("segment command %d is too short", i)
			}
			m.segments = append(m.segments, machoSegment{
				name:     string(bytes.TrimRight(c[8:24], "\x00")),
				cmdOff:   int(off),
				vmaddr:   le.Uint64(c[24:]),
				vmsize:   le.Uint64(c[32:]),
				fileoff:  le.Uint64(c[40:]),
				filesize: le.Uint64(c[48:]),
				maxprot:  le.Uint32(c[56:]),
				initprot: le.Uint32(c[60:]),
			})
		case lcCodeSignature:
			if size != 16 {
				return nil, errors.New("code signature command has the wrong size")
			}
			m.sigs = append(m.sigs, [2]uint64{uint64(le.Uint32(c[8:])), uint64(le.Uint32(c[12:]))})
		}
		off += size
	}
	if off != end {
		return nil, errors.New("load commands do not fill sizeofcmds")
	}
	return m, nil
}

func (m *machoFile) lastLinkedit() (machoSegment, error) {
	if len(m.segments) == 0 {
		return machoSegment{}, errors.New("no segments")
	}
	last := m.segments[len(m.segments)-1]
	if last.name != "__LINKEDIT" {
		return machoSegment{}, fmt.Errorf("the last segment is %q, not __LINKEDIT", last.name)
	}
	for _, s := range m.segments[:len(m.segments)-1] {
		if s.name == "__LINKEDIT" {
			return machoSegment{}, errors.New("more than one __LINKEDIT segment")
		}
		if s.fileoff+s.filesize > last.fileoff || s.vmaddr+s.vmsize > last.vmaddr {
			return machoSegment{}, fmt.Errorf("segment %q lies after __LINKEDIT", s.name)
		}
	}
	return last, nil
}

func roundUp(n, page uint64) uint64 { return (n + page - 1) / page * page }

func checkSignedLinkedit(m *machoFile, cpu uint32) error {
	le, err := m.lastLinkedit()
	if err != nil {
		return err
	}
	if le.maxprot != vmProtRead || le.initprot != vmProtRead {
		return fmt.Errorf("__LINKEDIT protection is max %#x init %#x, not read-only", le.maxprot, le.initprot)
	}
	size := uint64(len(m.data))
	if le.fileoff+le.filesize != size {
		return errors.New("__LINKEDIT does not end at the end of the file")
	}
	if len(m.sigs) != 1 {
		return fmt.Errorf("%d code signature commands, want 1", len(m.sigs))
	}
	if sig := m.sigs[0]; sig[0] < le.fileoff || sig[0]+sig[1] != size {
		return errors.New("the code signature is not the end of __LINKEDIT")
	}
	ok := le.vmsize == roundUp(le.filesize, 0x4000)
	if cpu == machoCPUAMD64 && le.vmsize == roundUp(le.filesize, 0x1000) {
		ok = true
	}
	if !ok {
		return fmt.Errorf("__LINKEDIT vmsize %#x is not filesize %#x rounded up to a page", le.vmsize, le.filesize)
	}
	return nil
}

func normalisedStripped(data []byte, cpu uint32) ([]byte, int, error) {
	m, err := parseMachO(data, cpu)
	if err != nil {
		return nil, 0, err
	}
	if len(m.sigs) != 0 {
		return nil, 0, errors.New("still has a code signature")
	}
	le, err := m.lastLinkedit()
	if err != nil {
		return nil, 0, err
	}
	out := bytes.Clone(data)
	clear(out[le.cmdOff+linkeditVMSizeOff : le.cmdOff+linkeditVMSizeOff+8])
	return out, le.cmdOff, nil
}

func darwinCompare(args []string) error {
	if len(args) != 4 {
		return errors.New("darwin-compare takes arm64|x86_64, the codesigned agent, and the CI and local agents with their signatures removed")
	}
	var cpu uint32
	switch args[0] {
	case "arm64":
		cpu = machoCPUARM64
	case "x86_64":
		cpu = machoCPUAMD64
	default:
		return fmt.Errorf("unknown architecture %q", args[0])
	}
	files := make([][]byte, 3)
	for i, p := range args[1:] {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[i] = b
	}
	signed, err := parseMachO(files[0], cpu)
	if err != nil {
		return fmt.Errorf("%s: %w", args[1], err)
	}
	if err := checkSignedLinkedit(signed, cpu); err != nil {
		return fmt.Errorf("%s: %w", args[1], err)
	}
	ci, ciOff, err := normalisedStripped(files[1], cpu)
	if err != nil {
		return fmt.Errorf("%s: %w", args[2], err)
	}
	local, localOff, err := normalisedStripped(files[2], cpu)
	if err != nil {
		return fmt.Errorf("%s: %w", args[3], err)
	}
	if ciOff != localOff || !bytes.Equal(ci, local) {
		return errors.New("the CI and local agents differ beyond the code signature and the __LINKEDIT vmsize")
	}
	return nil
}
