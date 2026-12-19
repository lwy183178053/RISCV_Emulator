package vm

import (
	"bytes"
	"fmt"
	"os"
	"time"

	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

// Boot 只预装固件和引导程序。U-Boot 查找 EFI，GRUB 从磁盘读取内核和 initrd。
func Boot(path, media string) error {
	if media != "" {
		if _, err := os.Stat(media); err != nil {
			return err
		}
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return fmt.Errorf("打开虚拟机目录失败，首次安装请同时传入安装镜像，%w", err)
	}
	defer dir.Close()
	cfg, err := loadConfig(dir)
	if err != nil {
		return err
	}
	sbi, err := firmware(dir, cfg.OpenSBI)
	if err != nil {
		return err
	}
	uboot, err := firmware(dir, cfg.UBoot)
	if err != nil {
		return err
	}
	input, restore, err := console()
	if err != nil {
		return err
	}
	defer restore()

	for {
		m := machine.New(cfg.MemoryMiB<<20, cfg.Cores, cfg.ThreadsPerCore)
		m.Model = cfg.Model
		err = cfg.attach(m, dir, media)
		if err == nil {
			err = m.Boot(sbi, uboot)
		}
		if err == nil {
			err = run(m, input)
		}
		m.CloseDisks()
		if err != nil || !m.Reboot {
			return err
		}
		// 安装后第一次重启相当于拔掉安装 U 盘。
		if media != "" {
			media = ""
			fmt.Println("已断开安装介质，正在从系统盘重启")
		}
	}
}

func run(m *machine.Machine, input <-chan []byte) error {
	for !m.Stopped {
		if input != nil {
			select {
			case data, ok := <-input:
				if !ok {
					input = nil
				}
				if bytes.IndexByte(data, 0x1d) >= 0 { // Ctrl+]
					return nil
				}
				m.UART.RX = append(m.UART.RX, data...)
			default:
			}
		}
		idleTicks, err := m.Run(1024)
		if err != nil {
			return err
		}
		// WFI 等待中断时也让宿主机休息。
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
