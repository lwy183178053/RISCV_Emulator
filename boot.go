package main

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/lwy183178053/RISCV_Emulator/internal/cpu"
	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

type bootConfig struct {
	kernel, initrd, disk, args string
	writable                   bool
}

// 快速模式指定 rv-shell 为 PID 1，完整模式让内核启动系统自带的 init。
func (cfg *bootConfig) ubuntu(systemd bool) {
	cfg.kernel = "images/ubuntu-Image"
	if cfg.disk == "" {
		cfg.disk = "images/ubuntu.img"
	}
	cfg.writable = cfg.writable || systemd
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

// 只把需要装入 RAM 的文件读进内存。磁盘镜像由 VirtIO 按扇区访问。
func readImage(path string, limit int64) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	image, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(image) == 0 || int64(len(image)) > limit {
		return nil, fmt.Errorf("%s 为空或超过 %d MiB", path, limit>>20)
	}
	return image, nil
}

func boot(cfg bootConfig, limit uint64) error {
	const ramSize = 512 << 20
	firmware := "firmware/fw_jump.bin"
	if cfg.kernel != "" {
		firmware = "firmware/fw_dynamic.bin"
		if cfg.args == "" {
			cfg.args = "console=ttyS0 earlycon=sbi"
		}
	}
	fw, err := readImage(firmware, 1<<20)
	if err != nil {
		return err
	}
	kernel, err := readImage(cfg.kernel, ramSize)
	if err != nil {
		return err
	}
	initrd, err := readImage(cfg.initrd, ramSize-int64(len(kernel)))
	if err != nil {
		return err
	}
	m := machine.New(ramSize)
	if cfg.disk != "" {
		if err = m.AttachDisk(cfg.disk, !cfg.writable); err != nil {
			return err
		}
		defer m.Disks[0].Close()
	}
	if err = m.Boot(fw, kernel, initrd, cfg.args); err != nil {
		return err
	}

	return runSystem(m, len(kernel) != 0, limit)
}

// 固件自检在跳入内核前结束，Linux 模式一直运行到客机关机。
func runSystem(m *machine.Machine, linux bool, limit uint64) error {
	var input <-chan []byte
	if linux {
		var restore func()
		var err error
		input, restore, err = console()
		if err != nil {
			return err
		}
		defer restore()
	}
	for n := uint64(0); !m.Stopped; n++ {
		if !linux && m.CPU.PC == m.RAM.Base+machine.KernelOffset && m.CPU.Priv == cpu.ModeS {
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
		idleTicks, err := m.Step()
		if err != nil {
			return fmt.Errorf("第 %d 步 PC=%#x %w", n, m.CPU.PC, err)
		}
		// 串口等待输入时让宿主机也休息，避免空闲的 Linux 占满一个核心。
		if idleTicks > 0 {
			time.Sleep(time.Duration(idleTicks) * time.Second / machine.Timebase)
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
