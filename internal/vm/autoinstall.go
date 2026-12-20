package vm

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"fmt"
	"os"
	"strings"

	"github.com/kdomanski/iso9660"
	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

const DefaultMedia = "images/jammy-live-server-riscv64.raw"

//go:embed autoinstall.yaml
var installConfig string

// 自动安装只在第一次上电时生效，重启后恢复虚拟机原有的硬件配置。
type autoInstall struct {
	seed string
	menu []byte
}

// 安装盘排第一，新建系统盘排第二。用系统盘的序列号选盘，避免按容量猜测。
func (a *autoInstall) attach(m *machine.Machine, dir *os.Root) error {
	id := rand.Text()
	iso, err := iso9660.NewWriter()
	if err != nil {
		return err
	}
	defer iso.Cleanup()
	data := fmt.Sprintf(installConfig, m.Disks[1].Serial)
	if err := iso.AddFile(strings.NewReader(data), "user-data"); err != nil {
		return err
	}
	if err := iso.AddFile(strings.NewReader("instance-id: "+id+"\n"), "meta-data"); err != nil {
		return err
	}
	var image bytes.Buffer
	if err := iso.WriteTo(&image, "CIDATA"); err != nil {
		return err
	}
	name := ".cidata-" + id + ".iso"
	if err := writeNew(dir, name, image.Bytes()); err != nil {
		return err
	}
	a.seed = name
	f, err := dir.Open(name)
	if err != nil {
		return err
	}
	return m.AttachDisk(f, true)
}

// Ubuntu 22.04.5 的 GRUB 菜单出现后，按 c 进入命令行，让 GRUB 自己从安装盘加载内核和 initrd。
const grubInstall = "c" +
	"linux /casper/vmlinux console=ttyS0 fsck.mode=skip sysctl.kernel.watchdog_thresh=60 autoinstall noprompt ---\r" +
	"initrd /casper/initrd\r" +
	"boot\r"

// 一行菜单可能分几次经串口送到宿主机，只保留可能与下一批拼接的末尾。
func (a *autoInstall) foundMenu(data []byte) bool {
	const title = "Try or Install Ubuntu Server"
	buf := append(a.menu, data...)
	a.menu = buf[max(0, len(buf)-len(title)+1):]
	return bytes.Contains(buf, []byte(title))
}
