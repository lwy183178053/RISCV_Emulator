package vm

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/lwy183178053/RISCV_Emulator/internal/display"
	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

// Boot 只预装固件和引导程序。U-Boot 从虚拟盘查找 EFI 或 extlinux。
func Boot(path, media string, unattended bool, jit *bool) error {
	var auto *autoInstall
	if unattended {
		auto = &autoInstall{}
		if media == "" {
			media = DefaultMedia
		}
	}
	if media != "" {
		if strings.EqualFold(filepath.Ext(media), ".gz") {
			return fmt.Errorf("请先解压安装镜像")
		}
		info, err := os.Stat(media)
		if err != nil {
			if media == DefaultMedia && os.IsNotExist(err) {
				return fmt.Errorf("请先用 tools/prepare-uboot.sh 准备安装镜像，%w", err)
			}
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
		return fmt.Errorf("打开虚拟机目录失败，首次安装请用 -autoinstall 或指定安装镜像，%w", err)
	}
	defer dir.Close()
	cfg, err := loadConfig(dir)
	if err != nil {
		return err
	}
	if jit != nil {
		cfg.JIT = *jit
	}
	// 手动安装要同时接入所有配置盘。自动安装只接入系统盘和两块只读介质。
	disks := len(cfg.Disks)
	if media != "" && auto == nil {
		disks++
	}
	if disks > machine.MaxDisks {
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
		m.HardwareAD = !cfg.Svade
		if cfg.PCI {
			m.EnablePCI()
			m.AttachRNG()
		}
		if d := cfg.Display; d != nil {
			m.AttachDisplay(d.Width, d.Height, d.ModeHz, d.Touchscreen)
		}
		if cfg.Sound != nil {
			m.AttachSound(cfg.Sound.Microphone)
		}
		if cfg.ConsolePorts > 0 {
			m.AttachConsole(cfg.ConsolePorts, cfg.AndroidSensors)
		}
		if cfg.JIT {
			for id := range m.Harts {
				if err := m.Harts[id].EnableJIT(); err != nil {
					m.Close()
					return fmt.Errorf("开启 JIT 失败，使用 -jit=false 可改用解释器。%w", err)
				}
			}
		}
		err = cfg.attach(m, dir, media, auto)
		if err == nil {
			err = m.Boot(sbi, uboot)
			// 带安装介质时，只有独占新建系统盘才会走到这里。上电失败时它仍是空盘。
			if err != nil && media != "" {
				m.CloseDisks()
				dir.Remove(cfg.Disks[0].File)
			}
		}
		if err == nil {
			err = run(m, input, cfg, auto)
		}
		m.Close()
		if auto != nil && auto.seed != "" {
			if removeErr := dir.Remove(auto.seed); err == nil {
				err = removeErr
			}
		}
		if err != nil || !m.Reboot {
			return err
		}
		// 重启前先回收上一轮的 RAM，避免同时占用两份客机内存。
		runtime.GC()
		// 安装后第一次重启相当于拔掉安装 U 盘。
		if media != "" {
			media = ""
			auto = nil
			fmt.Print("已断开安装介质，正在从系统盘重启\r\n")
		}
	}
}

func run(m *machine.Machine, input <-chan []byte, cfg config, auto *autoInstall) error {
	var d monitor
	if cfg.Display != nil {
		d = *cfg.Display
	}
	screen, err := display.Open(m, d.RefreshHz, d.Renderer)
	if err != nil {
		return err
	}
	defer screen.Close()
	network := cfg.Network
	var events chan netEvent
	// 默认安装离线完成，重启后再连接路由器，避免安装过程依赖外网。
	if auto != nil {
		fmt.Print("正在自动安装 Ubuntu Server，完成后自动重启。SSH 已配置为开机启动，默认密码仅限可信的实验网络。\r\n")
	} else if network != nil {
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
		idleTicks, err := m.Run(machine.DefaultQuantum)
		if err != nil {
			return err
		}
		// 独占设备与内存的轮次间隙才提交键鼠、帧和音频。
		if err := screen.Poll(); err != nil {
			return err
		}
		if len(m.UART.TX) != 0 {
			if auto != nil && auto.foundMenu(m.UART.TX) {
				m.UART.RX = append(m.UART.RX, grubInstall...)
				auto = nil
			}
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
