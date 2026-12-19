package main

import (
	"fmt"
	"os"
	"time"

	"github.com/lwy183178053/RISCV_Emulator/internal/cpu"
	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

type bootConfig struct {
	kernel, initrd, disk, args string
	writable                   bool
}

func (cfg *bootConfig) ubuntu(systemd bool) {
	cfg.kernel = "images/ubuntu-Image"
	if cfg.disk == "" {
		cfg.disk = "images/ubuntu.img"
	}
	if systemd {
		cfg.writable = true
	}
	if cfg.args != "" {
		return
	}
	cfg.args = "console=ttyS0 earlycon=sbi root=/dev/vda"
	if cfg.writable {
		cfg.args += " rw"
	} else {
		cfg.args += " ro"
	}
	if systemd {
		cfg.args += " nompath cloud-init=disabled systemd.unit=multi-user.target systemd.show_status=1" +
			" systemd.mask=serial-getty@ttyS0.service systemd.debug_shell=ttyS0"
	} else {
		cfg.args += " init=/usr/local/sbin/rv-shell"
	}
}

func readImage(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	image, err := os.ReadFile(path)
	if err == nil && len(image) == 0 {
		return nil, fmt.Errorf("%s 是空文件", path)
	}
	return image, err
}

func boot(cfg bootConfig, limit uint64) error {
	firmware := "firmware/fw_jump.bin"
	if cfg.kernel != "" {
		firmware = "firmware/fw_dynamic.bin"
		if cfg.args == "" {
			cfg.args = "console=ttyS0 earlycon=sbi"
		}
	}
	fw, err := readImage(firmware)
	if err != nil {
		return err
	}
	kernel, err := readImage(cfg.kernel)
	if err != nil {
		return err
	}
	initrd, err := readImage(cfg.initrd)
	if err != nil {
		return err
	}
	m := machine.New(512 << 20)
	if cfg.disk != "" {
		if err = m.AttachDisk(cfg.disk, !cfg.writable); err != nil {
			return err
		}
		defer m.Disks[0].Close()
	}
	if err = m.Boot(fw, kernel, initrd, cfg.args); err != nil {
		return err
	}

	var input <-chan []byte
	if len(kernel) != 0 {
		var restore func()
		input, restore, err = console()
		if err != nil {
			return err
		}
		defer restore()
	}
	for n := uint64(0); !m.Stopped; n++ {
		if len(kernel) == 0 && m.CPU.PC == m.RAM.Base+machine.KernelOffset && m.CPU.Priv == cpu.ModeS {
			fmt.Printf("已进入 S 模式，PC=%#x，a0=%d，a1=%#x，步数=%d\n", m.CPU.PC, m.CPU.X[10], m.CPU.X[11], n)
			return nil
		}
		if limit != 0 && n >= limit {
			return fmt.Errorf("已达 %d 步，PC=%#x，特权级=%d", n, m.CPU.PC, m.CPU.Priv)
		}
		if input != nil && n%1024 == 0 {
			select {
			case data, ok := <-input:
				if !ok {
					input = nil
				}
				if len(data) == 1 && data[0] == 0x1d { // Ctrl+]
					return nil
				}
				m.UART.RX = append(m.UART.RX, data...)
			default:
			}
		}
		start := m.CLINT.MTime
		trace, err := m.Step()
		if err != nil {
			return fmt.Errorf("第 %d 步 PC=%#x %w", n, m.CPU.PC, err)
		}
		// 串口等待输入时让宿主机也休息，避免空闲的 Linux 占满一个核心。
		if trace.Name == "WFI" && m.CLINT.MTime > start+1 {
			time.Sleep(time.Duration(m.CLINT.MTime-start) * time.Second / machine.Timebase)
		}
		if len(m.UART.TX) != 0 {
			if _, err := os.Stdout.Write(m.UART.TX); err != nil {
				return err
			}
			m.UART.TX = m.UART.TX[:0]
		}
	}
	return nil
}
