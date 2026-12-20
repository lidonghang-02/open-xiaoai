package main

import (
	"crypto/sha256"
	"debug/elf"
	"debug/gosym"
	"encoding/binary"
	"fmt"
	"os"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	for _, name := range []string{"chat", "test-client", "oh2p-audio"} {
		b, e := os.ReadFile(name)
		must(e)
		f, e := elf.Open(name)
		must(e)
		text := f.Section(".text")
		pcln := f.Section(".gopclntab")
		if f.Machine != elf.EM_RISCV || f.Class != elf.ELFCLASS64 || text == nil || pcln == nil {
			panic("expected Go riscv64 ELF")
		}
		data, e := pcln.Data()
		must(e)
		must(f.Close())
		table, e := gosym.NewTable(nil, gosym.NewLineTable(data, text.Addr))
		must(e)
		ticks := table.LookupFunc("runtime.cputicks")
		nano := table.LookupFunc("internal/sync.runtime_nanotime")
		if ticks == nil || nano == nil {
			panic("unsupported Go runtime: missing timing functions")
		}
		fmt.Printf("%s %x -> %x\n", name, ticks.Entry, nano.Entry)
		pos := ticks.Entry - text.Addr + text.Offset
		off := int64(nano.Entry) - int64(ticks.Entry)
		if off < -1048576 || off >= 1048576 || off%2 != 0 || binary.LittleEndian.Uint32(b[pos:]) != 0xc0102573 {
			panic("unexpected code")
		}
		// Tail call runtime.nanotime (same Go internal ABI, int64 result).
		d := uint32(off)
		binary.LittleEndian.PutUint32(b[pos:], 0x6f|((d>>20)&1)<<31|((d>>1)&1023)<<21|((d>>11)&1)<<20|(d&0xff000))
		must(os.WriteFile(name+"-d1", b, 0755))
		fmt.Printf("%x\n", sha256.Sum256(b))
	}
}
