package vm

import (
	"fmt"
	"os"

	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

// 安装介质来自命令行，只参与首次上电。配置里的第一块盘始终是系统盘。
func (cfg config) attach(m *machine.Machine, dir *os.Root, media string, auto *autoInstall) (err error) {
	if auto != nil && media == "" {
		return fmt.Errorf("自动安装需要只读安装镜像")
	}
	if cfg.Network != nil {
		if err := cfg.Network.attach(m); err != nil {
			return err
		}
	}
	if media != "" {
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
				return fmt.Errorf("找不到系统盘 %s，首次安装请在目录前加 -autoinstall 或在目录后指定安装镜像，%w", d.File, err)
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
		if auto != nil {
			// 只把刚创建的系统盘交给自动安装器。其余数据盘等安装后再接入。
			return auto.attach(m, dir)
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
	if system && installing {
		return d.create(dir)
	}
	f, err := dir.OpenFile(d.File, os.O_RDWR, 0)
	if !system && os.IsNotExist(err) && d.SizeGiB > 0 {
		return d.create(dir)
	}
	return f, false, err
}

func (d disk) create(dir *os.Root) (*os.File, bool, error) {
	if d.SizeGiB == 0 {
		return nil, false, fmt.Errorf("新建 %s 需要指定 size_gib", d.File)
	}
	f, err := dir.OpenFile(d.File, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if os.IsExist(err) {
		return nil, false, fmt.Errorf("%s 已存在。启动已有系统请只传虚拟机目录，重新安装请指定新目录", d.File)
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
