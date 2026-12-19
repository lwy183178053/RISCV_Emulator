package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

// 与 testdata/add.s 相同的小端机器码，首次运行不需要交叉编译器。
var demo = []byte{
	0x93, 0x00, 0xA0, 0x00, // addi x1, x0, 10
	0x13, 0x01, 0x40, 0x01, // addi x2, x0, 20
	0xB3, 0x81, 0x20, 0x00, // add  x3, x1, x2
}

func main() {
	path := flag.String("bin", "", "裸机器码文件，默认运行内置加法示例")
	steps := flag.Uint64("steps", 0, "最多执行的步数，默认不限")
	sbi := flag.Bool("sbi", false, "只运行 OpenSBI，进入 S 模式后停止")
	ubuntu := flag.Bool("ubuntu", false, "启动 Ubuntu 22.04.5，默认只读串口 Shell")
	systemd := flag.Bool("systemd", false, "搭配 -ubuntu，读写挂载磁盘并启动 systemd 和本地 root 控制台")
	var cfg bootConfig
	flag.StringVar(&cfg.kernel, "kernel", "", "自定义未压缩的 RISC-V Linux Image")
	flag.StringVar(&cfg.initrd, "initrd", "", "可选的 initramfs")
	flag.StringVar(&cfg.disk, "disk", "", "VirtIO 原始磁盘文件")
	flag.BoolVar(&cfg.writable, "rw", false, "允许写入磁盘镜像")
	flag.StringVar(&cfg.args, "append", "", "替换默认内核命令行")
	flag.Parse()

	modes := 0
	for _, chosen := range []bool{*path != "", *sbi, *ubuntu, cfg.kernel != ""} {
		if chosen {
			modes++
		}
	}
	linux := *ubuntu || cfg.kernel != ""
	if flag.NArg() != 0 || modes > 1 || *systemd && !*ubuntu ||
		!linux && (cfg.initrd != "" || cfg.disk != "" || cfg.args != "" || cfg.writable) ||
		cfg.writable && cfg.disk == "" && !*ubuntu {
		flag.Usage()
		os.Exit(2)
	}
	var err error
	if *sbi || linux {
		if *ubuntu {
			cfg.ubuntu(*systemd)
		}
		err = boot(cfg, *steps)
	} else {
		err = run(*path, *steps)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path string, steps uint64) error {
	const ramSize = 256 << 20 // 256 MiB
	program := demo
	if path != "" {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		program, err = io.ReadAll(io.LimitReader(file, ramSize+1))
		if err != nil {
			return err
		}
	}
	if len(program) == 0 || len(program) > ramSize || len(program)%2 != 0 {
		return fmt.Errorf("程序长度 %d 字节无效，需要 2 的正整数倍且不超过 256 MiB", len(program))
	}

	m := machine.New(ramSize)
	copy(m.RAM.Data, program)
	end := m.RAM.Base + uint64(len(program))

	// 约定刚好到达镜像末尾时停止。跳到其他越界地址应报告错误。
	for n := uint64(0); !m.Stopped && m.CPU.PC != end && (steps == 0 || n < steps); n++ {
		pc := m.CPU.PC
		if pc < m.RAM.Base || pc > end {
			return fmt.Errorf("PC=0x%X 超出程序范围", pc)
		}
		if pc == end-2 && m.RAM.Data[pc-m.RAM.Base]&3 == 3 {
			return fmt.Errorf("PC=0x%X 指令不完整", pc)
		}
		trace, err := m.Step()
		if err != nil {
			return fmt.Errorf("PC=0x%X %w", pc, err)
		}
		fmt.Printf("PC=0x%08X  0x%0*X  %-4s", trace.PC, trace.Length*2, trace.Word, trace.Name)
		if trace.Dest == "x" {
			fmt.Printf("  x%d = %d", trace.RD, m.CPU.X[trace.RD])
		}
		if trace.Dest == "f" {
			fmt.Printf("  f%d = 0x%016X", trace.RD, m.CPU.F[trace.RD])
		}
		if len(m.UART.TX) != 0 {
			fmt.Printf("  UART TX = %q", m.UART.TX)
			m.UART.TX = m.UART.TX[:0]
		}
		fmt.Println()
	}
	fmt.Printf("下一条 PC=0x%08X\n", m.CPU.PC)
	return nil
}
