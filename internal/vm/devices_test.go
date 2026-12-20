package vm

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

func TestIdleInput(t *testing.T) {
	m := machine.New(64, 1, 1)
	m.Write(m.RAM.Base, 4, 0x10500073) // WFI
	m.CLINT.MTimeCmp[0] = 100
	input := make(chan []byte, 2)
	input <- []byte{'A'}
	input <- []byte{0x1d} // Ctrl+]
	if err := run(m, input, nil, nil); err != nil {
		t.Fatal(err)
	}
	if string(m.UART.RX) != "A" || m.CLINT.MTime != 1 {
		t.Fatal("已有串口输入时，时钟只能前进 WFI 本身占用的一步")
	}
}

func TestRouterAddress(t *testing.T) {
	m := machine.New(64, 1, 1)
	n := network{MAC: "02:aa:bb:cc:dd:ee"}
	if err := n.attach(m); err != nil || netip.AddrPortFrom(n.RouterIP, n.RouterPort) != defaultRouter {
		t.Fatal("旧机器未使用默认路由器", err)
	}
	n.RouterIP = netip.MustParseAddr("0.0.0.0")
	if n.attach(m) == nil {
		t.Fatal("应拒绝非本机回环地址")
	}
}

func TestCPUConfig(t *testing.T) {
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	for _, tc := range []struct {
		fields string
		harts  int
		svade  bool
	}{
		{"", 1, true},
		{`"svade":false,`, 1, false},
		{`"cores":2,"threads_per_core":2,`, 4, true},
		{`"cores":16,"threads_per_core":2,`, 32, true},
		{`"cores":0,`, 0, false},
		{`"threads_per_core":-1,`, 0, false},
		{`"cores":11,"threads_per_core":3,`, 0, false},
	} {
		data := "{" + tc.fields + `"disks":[{"file":"system.img"}]}`
		if err := dir.WriteFile("config.json", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfig(dir)
		if (err != nil) != (tc.harts == 0) || err == nil && cfg.Cores*cfg.ThreadsPerCore != tc.harts {
			t.Fatalf("拓扑 %s 解析结果错误 %v", data, err)
		}
		if err == nil && cfg.Svade != tc.svade {
			t.Fatalf("Svade 开关解析错误 %s", data)
		}
	}
}

func installFixture(t *testing.T) (*os.Root, config, string) {
	t.Helper()
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	cfg, err := loadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	media := filepath.Join(dir.Name(), "install.raw")
	if err := os.WriteFile(media, make([]byte, 512), 0600); err != nil {
		t.Fatal(err)
	}
	return dir, cfg, media
}

func TestInstallDisks(t *testing.T) {
	dir, cfg, media := installFixture(t)
	m := machine.New(64, 1, 1)
	defer m.CloseDisks()
	cfg.Disks = append(cfg.Disks, disk{File: "install.raw", ReadOnly: true})
	if err := cfg.attach(m, dir, media, nil); err == nil {
		t.Fatal("同一安装盘不能接入两次")
	}
	if _, err := dir.Stat("system.img"); !os.IsNotExist(err) {
		t.Fatal("接入失败后不应留下新建空盘")
	}
	cfg.Disks = cfg.Disks[:1]
	if err := cfg.attach(m, dir, media, nil); err != nil {
		t.Fatal(err)
	}
	a, b := m.Disks[0], m.Disks[1]
	if !a.ReadOnly || b.ReadOnly || b.SizeBytes != 16<<30 || a.Serial == b.Serial || a.IRQ == b.IRQ || m.Net == nil || m.Net.IRQ != 9 {
		t.Fatal("安装盘和空白目标盘配置错误")
	}
	second := machine.New(64, 1, 1)
	defer second.CloseDisks()
	if err := cfg.attach(second, dir, "", nil); err == nil {
		t.Fatal("另一实例不能同时写入系统盘")
	}
	m.CloseDisks()
	if err := cfg.attach(second, dir, media, nil); err == nil {
		t.Fatal("安装不能覆盖已有系统盘")
	}
	if err := cfg.attach(second, dir, "", nil); err != nil || len(second.Disks) != 1 {
		t.Fatal("关机后应能从同一目录独立启动", err)
	}
}

func TestAutoInstall(t *testing.T) {
	dir, cfg, media := installFixture(t)
	cfg.Disks = append(cfg.Disks, disk{File: "data.img", SizeGiB: 32})
	m := machine.New(64, 1, 1)
	defer m.Close()
	auto := &autoInstall{}
	if err := cfg.attach(m, dir, media, auto); err != nil {
		t.Fatal(err)
	}
	if len(m.Disks) != 3 || !m.Disks[0].ReadOnly || m.Disks[1].ReadOnly || !m.Disks[2].ReadOnly {
		t.Fatal("自动安装时应只有系统盘可写")
	}
	if _, err := dir.Stat("data.img"); !os.IsNotExist(err) {
		t.Fatal("自动安装时不应碰额外的数据盘")
	}
	seed, err := readSmall(dir, auto.seed)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"CIDATA", "meta-data", "user-data", "#cloud-config", "serial: '" + m.Disks[1].Serial + "'",
		"name: admin", "name: root", "install-server: true", "allow-pw: true",
	} {
		if !bytes.Contains(seed, []byte(want)) {
			t.Fatalf("应答盘缺少 %s", want)
		}
	}
	if auto.foundMenu([]byte("GRUB\r\nTry or Inst")) || !auto.foundMenu([]byte("all Ubuntu Server\r\n")) {
		t.Fatal("应能识别跨串口批次的 GRUB 菜单")
	}
}
