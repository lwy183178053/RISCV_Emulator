package vm

import (
	"fmt"
	"os"
	"strings"

	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

// 安装介质来自命令行，只参与首次上电。配置里的第一块盘始终是系统盘。
func (cfg config) attach(m *machine.Machine, dir *os.Root, media string) (err error) {
	if cfg.Network != nil {
		if err := cfg.Network.attach(m); err != nil {
			return err
		}
	}
	if media != "" {
		if strings.HasSuffix(strings.ToLower(media), ".gz") {
			return fmt.Errorf("请先解压安装镜像")
		}
		f, err := os.Open(media)
		if err != nil {
			return err
		}
		if err := m.AttachDisk(f, true); err != nil {
			return err
		}
	}

	// 接入失败时只撤销本次独占创建、还未上电的空盘。
	var created []string
	defer func() {
		if err != nil {
			m.CloseDisks()
			for _, name := range created {
				dir.Remove(name)
			}
		}
	}()
	for i, d := range cfg.Disks {
		system := i == 0
		f, fresh, err := d.open(dir, system, media != "")
		if err != nil {
			if system && os.IsNotExist(err) {
				return fmt.Errorf("找不到系统盘 %s，首次安装请在目录后加上安装镜像路径，%w", d.File, err)
			}
			return err
		}
		if fresh {
			created = append(created, d.File)
		}
		if !d.ReadOnly {
			if err := lockDisk(f); err != nil {
				f.Close()
				return fmt.Errorf("无法锁定 %s，请检查是否已有实例在运行，%w", d.File, err)
			}
		}
		if err := m.AttachDisk(f, d.ReadOnly); err != nil {
			return err
		}
	}
	return nil
}

// 系统盘只在安装时创建。额外的数据盘指定容量后可按需创建。
func (d disk) open(dir *os.Root, system, installing bool) (file *os.File, created bool, err error) {
	if d.ReadOnly {
		f, err := dir.Open(d.File)
		return f, false, err
	}
	if !system || !installing {
		f, err := dir.OpenFile(d.File, os.O_RDWR, 0)
		if !os.IsNotExist(err) || system || d.SizeGiB == 0 {
			return f, false, err
		}
	}
	if d.SizeGiB < 1 || d.SizeGiB >= 1<<33 { // 转成字节后需能用 int64 表示
		return nil, false, fmt.Errorf("新建 %s 需要有效的 size_gib", d.File)
	}
	f, err := dir.OpenFile(d.File, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if os.IsExist(err) {
		return nil, false, fmt.Errorf("%s 已存在。启动已有系统请去掉安装镜像，重新安装请指定新目录", d.File)
	}
	if err != nil {
		return nil, false, err
	}
	if err := resizeDisk(f, d.SizeGiB<<30); err != nil {
		f.Close()
		dir.Remove(d.File)
		return nil, false, err
	}
	return f, true, nil
}
