package main

import (
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
)

var binaryKeyLists = []struct{ label, symbol string }{
	{"production", "patchmon-agent/internal/release.productionKeyList"},
	{"root", "patchmon-agent/internal/release.rootKeyList"},
	{"edge", "patchmon-agent/internal/release.edgeKeyList"},
	{"preview", "patchmon-agent/internal/release.previewKeyList"},
}

func binaryKeys(args []string) error {
	if len(args) != 1 {
		return errors.New("binary-keys takes one unstripped linux/amd64 agent binary")
	}
	lists, err := readBinaryKeyLists(args[0])
	if err != nil {
		return err
	}
	for _, l := range binaryKeyLists {
		keys, ok := lists[l.label]
		if !ok {
			continue
		}
		fmt.Printf("list %s\n", l.label)
		for _, k := range keys {
			fmt.Printf("%s %s\n", l.label, k)
		}
	}
	return nil
}

// readBinaryKeyLists reads the linked initial value of each key list from the symbol table, without running the binary.
func readBinaryKeyLists(path string) (map[string][]string, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if f.Class != elf.ELFCLASS64 || f.Data != elf.ELFDATA2LSB || f.Machine != elf.EM_X86_64 {
		return nil, errors.New("binary-keys needs a linux/amd64 ELF binary")
	}
	syms, err := f.Symbols()
	if err != nil {
		return nil, fmt.Errorf("the binary has no symbol table; build it without -s: %w", err)
	}
	out := map[string][]string{}
	for _, l := range binaryKeyLists {
		var sym *elf.Symbol
		for i := range syms {
			if syms[i].Name == l.symbol {
				if sym != nil {
					return nil, fmt.Errorf("%s appears twice in the symbol table", l.symbol)
				}
				sym = &syms[i]
			}
		}
		if sym == nil {
			continue
		}
		if sym.Size != 24 {
			return nil, fmt.Errorf("%s is %d bytes, not a slice header", l.symbol, sym.Size)
		}
		keys, err := readStringSlice(f, sym.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", l.symbol, err)
		}
		out[l.label] = keys
	}
	for _, need := range []string{"production", "root"} {
		if _, ok := out[need]; !ok {
			return nil, fmt.Errorf("the binary has no %s key list symbol", need)
		}
	}
	return out, nil
}

func readStringSlice(f *elf.File, addr uint64) ([]string, error) {
	hdr, err := readAt(f, addr, 24)
	if err != nil {
		return nil, err
	}
	ptr, n := binary.LittleEndian.Uint64(hdr), binary.LittleEndian.Uint64(hdr[8:])
	if n > 64 {
		return nil, fmt.Errorf("slice length %d is implausible", n)
	}
	var keys []string
	for i := uint64(0); i < n; i++ {
		sh, err := readAt(f, ptr+16*i, 16)
		if err != nil {
			return nil, err
		}
		sp, sl := binary.LittleEndian.Uint64(sh), binary.LittleEndian.Uint64(sh[8:])
		if sl > 256 {
			return nil, fmt.Errorf("string length %d is implausible", sl)
		}
		b, err := readAt(f, sp, sl)
		if err != nil {
			return nil, err
		}
		keys = append(keys, string(b))
	}
	return keys, nil
}

func readAt(f *elf.File, addr, n uint64) ([]byte, error) {
	if n == 0 {
		return nil, nil
	}
	for _, s := range f.Sections {
		if s.Flags&elf.SHF_ALLOC == 0 || addr < s.Addr || addr+n > s.Addr+s.Size {
			continue
		}
		buf := make([]byte, n)
		if s.Type == elf.SHT_NOBITS {
			return buf, nil
		}
		if _, err := s.ReadAt(buf, int64(addr-s.Addr)); err != nil {
			return nil, err
		}
		return buf, nil
	}
	return nil, fmt.Errorf("address %#x is not in the binary's loaded sections", addr)
}
