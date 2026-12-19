//go:build integration

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/cpu"
	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

// BusyBox 在内存运行，两个临时盘分别接为只读 vda 和可写 vdb。
func TestTwoDisks(t *testing.T) {
	m := machine.New(512 << 20)
	dir := t.TempDir()
	for i, name := range []string{"a", "b"} {
		path := filepath.Join(dir, name)
		data := make([]byte, 1<<20)
		copy(data, "before")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := m.AttachDisk(path, i == 0); err != nil {
			t.Fatal(err)
		}
		defer m.Disks[i].Close()
	}
	load := func(path string) []byte {
		b, err := readImage(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if err := m.Boot(load("firmware/fw_dynamic.bin"), load("images/ubuntu-Image"), load("images/busybox.cpio"), "console=ttyS0 earlycon=sbi"); err != nil {
		t.Fatal(err)
	}

	var log bytes.Buffer
	entered, sent := false, false
	for n := 0; !m.Stopped; n++ {
		if n > 2_000_000_000 {
			t.Fatalf("启动超时\n%s", log.String())
		}
		if !entered && m.CPU.PC == m.RAM.Base+machine.KernelOffset {
			entered = true
			if m.CPU.Priv != cpu.ModeS || m.CPU.X[10] != 0 || m.CPU.X[11] != 0x9fe00000 || m.CPU.CSR[0x180] != 0 {
				t.Fatal("Linux 入口的特权级、hart、DTB 或 satp 错误")
			}
		}
		if _, err := m.Step(); err != nil {
			t.Fatal(err)
		}
		if len(m.UART.TX) == 0 {
			continue
		}
		log.Write(m.UART.TX)
		m.UART.TX = m.UART.TX[:0]
		if !sent && bytes.HasSuffix(log.Bytes(), []byte("/ # ")) {
			sent = true
			m.UART.RX = []byte("uname -m; cat /sys/block/vda/ro /sys/block/vdb/ro; head -c 6 /dev/vda; echo; " +
				"printf denied >/dev/vda; printf passed >/dev/vdb; sync; exit\r")
		}
	}
	if !entered {
		t.Fatal("未观察到 Linux 入口")
	}
	// 直接检查内核报告的只读标志和关机后的文件内容，不依赖 shell 的报错措辞。
	output := strings.ReplaceAll(log.String(), "\r", "")
	for _, needle := range []string{"\nriscv64\n1\n0\nbefore\n", "Power down"} {
		if !strings.Contains(output, needle) {
			t.Fatalf("缺少 %s\n%s", needle, log.String())
		}
	}
	for name, want := range map[string]string{"a": "before", "b": "passed"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || len(data) != 1<<20 || string(data[:6]) != want {
			t.Fatalf("磁盘 %s 内容错误 %v", name, err)
		}
	}
}
