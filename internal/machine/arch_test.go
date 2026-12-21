//go:build arch

package machine

import (
	"debug/elf"
	"flag"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// 仅用于执行带 tohost 的 RV64 架构自检程序，不进入虚拟机启动流程。
var elfDir = flag.String("elfdir", "", "ACT 或 riscv-tests 的 ELF 目录")
var testJIT = flag.Bool("jit", false, "用 JIT 运行架构测试")

func TestArchitecture(t *testing.T) {
	if *elfDir == "" {
		t.Skip("请通过 -elfdir 指定测试程序目录")
	}
	count := 0
	err := filepath.WalkDir(*elfDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".elf") && !(strings.HasPrefix(name, "rv64") && filepath.Ext(name) == "") {
			return nil
		}
		count++
		t.Run(name, func(t *testing.T) { runELF(t, path) })
		return nil
	})
	if err != nil || count == 0 {
		t.Fatalf("未能读取测试程序 %q，%v", *elfDir, err)
	}
	t.Logf("执行了 %d 个 RV64 程序", count)
}

func runELF(t *testing.T, path string) {
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Machine != elf.EM_RISCV || f.Class != elf.ELFCLASS64 || f.Data != elf.ELFDATA2LSB {
		t.Fatal("需要小端 RV64 ELF")
	}
	m := New(4<<20, 1, 1)
	defer m.Close()
	h := &m.Harts[0]
	h.PC = f.Entry
	if *testJIT {
		if err := h.EnableJIT(); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD {
			continue
		}
		segment, err := m.RAM.Range(p.Paddr, p.Memsz)
		if err != nil || p.Filesz > p.Memsz {
			t.Fatalf("无效的加载段，地址 %#x 大小 %#x", p.Paddr, p.Memsz)
		}
		if _, err := io.ReadFull(p.Open(), segment[:p.Filesz]); err != nil {
			t.Fatal(err)
		}
	}

	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	var tohost uint64
	for _, symbol := range syms {
		if symbol.Name == "tohost" {
			tohost = symbol.Value
		}
	}
	if !m.RAM.IsRAM(tohost, 8) {
		t.Fatal("缺少有效的 tohost 符号")
	}
	for n := 0; n < 100_000_000 && !m.Stopped; n += 1024 {
		idle, err := m.Run(1024)
		if err != nil {
			t.Fatal(err)
		}
		result, _ := m.RAM.Read(tohost, 8)
		if result == 1 {
			return
		}
		// ACT 也用 tohost 输出字符（设备 1、命令 1）。只有设备 0 的退出码表示结果。
		if result>>48 == 0 && result&1 != 0 {
			break
		}
		m.CLINT.MTime += idle
	}
	result, _ := m.RAM.Read(tohost, 8)
	t.Fatalf("自检未通过，tohost=%#x pc=%#x mcause=%#x mtval=%#x\n%s",
		result, h.PC, h.CSR[0x342], h.CSR[0x343], m.UART.TX)
}
