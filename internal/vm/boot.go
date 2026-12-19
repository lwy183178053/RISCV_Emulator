package vm

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sync"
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
		if err := cfg.attach(m, dir, media); err != nil {
			return err
		}
		err = m.Boot(sbi, uboot)
		if err == nil {
			err = run(m, input, cfg.Network)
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

func run(m *machine.Machine, input <-chan []byte, network *network) error {
	var events chan netEvent
	if network != nil {
		ctx, cancel := context.WithCancel(context.Background())
		events = make(chan netEvent, 64)
		var link sync.WaitGroup
		link.Go(func() { network.connect(ctx, events) })
		// 关机和重启前等网卡关闭连接，避免宿主机强行重置 TCP。
		defer func() {
			cancel()
			link.Wait()
		}()
	}

	for !m.Stopped {
		idleTicks, err := m.Run(1024)
		if err != nil {
			return err
		}
		if len(m.UART.TX) != 0 {
			if _, err := os.Stdout.Write(m.UART.TX); err != nil {
				return err
			}
			m.UART.TX = m.UART.TX[:0]
		}

		// 两个缓冲通道都只有本循环读取。CPU 忙且没有输入时直接执行下一轮。
		var wake <-chan time.Time
		if idleTicks > 0 {
			wake = time.After(time.Duration(idleTicks) * time.Second / machine.Timebase)
		} else if len(input) == 0 && len(events) == 0 {
			continue
		}
		// 全部 hart 都在 WFI 时，按键和网卡都能提前唤醒模拟器。
		select {
		case <-wake:
		case data, ok := <-input:
			if !ok {
				input = nil
				continue
			}
			if bytes.IndexByte(data, 0x1d) >= 0 { // Ctrl+]
				return nil
			}
			m.UART.RX = append(m.UART.RX, data...)
		case e := <-events:
			if e.frame == nil {
				m.Net.SetLink(e.tx)
			} else if err := m.Net.Receive(&m.RAM, e.frame); err != nil {
				return err
			}
		}
	}
	return nil
}
