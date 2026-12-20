package vm

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

// Boot 只预装固件和引导程序。U-Boot 查找 EFI，GRUB 从磁盘读取内核和 initrd。
func Boot(path, media string) error {
	if media != "" {
		if strings.EqualFold(filepath.Ext(media), ".gz") {
			return fmt.Errorf("请先解压安装镜像")
		}
		info, err := os.Stat(media)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 || info.Size()%512 != 0 {
			return fmt.Errorf("安装镜像必须是 512 字节对齐的非空磁盘文件")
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
	if len(cfg.Disks) > machine.MaxDisks || media != "" && len(cfg.Disks) == machine.MaxDisks {
		return fmt.Errorf("含安装介质最多接入 %d 块磁盘", machine.MaxDisks)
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
		m.Close()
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
		// 分批同步各 hart，减少 goroutine 唤醒。批内仍按定时器和设备变化采样中断。
		idleTicks, err := m.Run(16384)
		if err != nil {
			return err
		}
		if len(m.UART.TX) != 0 {
			if _, err := os.Stdout.Write(m.UART.TX); err != nil {
				return err
			}
			m.UART.TX = m.UART.TX[:0]
		}

		// 已有输入就立即处理。只有所有 hart 都在 WFI 且没有输入时才等待。
		var start time.Time
		var wake <-chan time.Time
		if len(input) == 0 && len(events) == 0 {
			if idleTicks == 0 {
				continue
			}
			start = time.Now()
			wake = time.After(time.Duration(idleTicks))
		}
		select {
		case <-wake:
		case data, ok := <-input:
			if !ok {
				input = nil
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
		// 串口或网卡可提前唤醒，也不能因宿主机调度延迟而越过下一个定时器。
		if wake != nil {
			m.CLINT.MTime += min(idleTicks, uint64(time.Since(start)))
		}
	}
	return nil
}
