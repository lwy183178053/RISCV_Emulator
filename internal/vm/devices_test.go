package vm

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

func checkErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestIdleInput(t *testing.T) {
	m := machine.New(64, 1, 1)
	m.Write(m.RAM.Base, 4, 0x10500073) // WFI
	m.CLINT.MTimeCmp[0] = 100
	input := make(chan []byte, 2)
	input <- []byte{'A'}
	input <- []byte{0x1d} // Ctrl+]
	checkErr(t, run(m, input, config{}, nil))
	if string(m.UART.RX) != "A" || m.CLINT.MTime != 1 {
		t.Fatal("已有串口输入时，时钟只能前进 WFI 本身占用的一步")
	}
}

func TestRouterAddress(t *testing.T) {
	m := machine.New(64, 1, 1)
	n := network{MAC: "02:aa:bb:cc:dd:ee"}
	cfg := config{Network: &n}
	if err := cfg.attachNetwork(m); err != nil || netip.AddrPortFrom(n.RouterIP, n.RouterPort) != defaultRouter {
		t.Fatal("旧机器未使用默认路由器", err)
	}
	n.RouterIP = netip.MustParseAddr("0.0.0.0")
	if cfg.attachNetwork(m) == nil {
		t.Fatal("应拒绝非本机回环地址")
	}
}

func TestIsolatedNICs(t *testing.T) {
	m := machine.New(64, 1, 1)
	const a, b = "02:aa:bb:cc:dd:01", "02:aa:bb:cc:dd:02"
	for _, macs := range [][]string{{a, "bad"}, {a, a}, {a, b, a, b}, {"01:aa:bb:cc:dd:01"}} {
		if (config{IsolatedNICs: macs}).attachNetwork(m) == nil {
			t.Fatalf("应拒绝网卡配置 %v", macs)
		}
	}
	// 配置出错时没有占用首张网卡的 MMIO 窗口。
	const slot = 0x10009000
	if _, err := m.Read(slot, 4); err == nil {
		t.Fatal("网卡配置失败后留下了设备")
	}
	cfg := config{IsolatedNICs: []string{a, b}}
	checkErr(t, cfg.attachNetwork(m))
	if link, err := m.Read(slot+0x106, 1); err != nil || link != 1 || m.Net != nil {
		t.Fatal("隔离网卡需要本地链路，无需连接路由器", link, err)
	}
	cfg.Network = &network{MAC: "02:aa:bb:cc:dd:03"}
	checkErr(t, cfg.attachNetwork(m))
	if m.Net == nil || m.Net.IRQ != 19 {
		t.Fatal("连接路由器的网卡应排在两张隔离网卡之后")
	}
}

func testRoot(t *testing.T) *os.Root {
	t.Helper()
	dir, err := os.OpenRoot(t.TempDir())
	checkErr(t, err)
	t.Cleanup(func() { dir.Close() })
	return dir
}

func TestCPUConfig(t *testing.T) {
	dir := testRoot(t)
	for _, tc := range []struct {
		fields string
		harts  int
		svade  bool
	}{
		{"", 1, true},
		{`"svade":false,`, 1, false},
		{`"cores":2,"threads_per_core":2,`, 4, true},
		{`"cores":11,"threads_per_core":3,`, 33, true},
		{`"cores":32,"threads_per_core":2,`, 64, true},
		{`"cores":0,`, 0, false},
		{`"threads_per_core":-1,`, 0, false},
		{`"cores":13,"threads_per_core":5,`, 0, false},
	} {
		data := "{" + tc.fields + `"disks":[{"file":"system.img"}]}`
		checkErr(t, dir.WriteFile("config.json", []byte(data), 0600))
		cfg, err := loadConfig(dir)
		if tc.harts == 0 {
			if err == nil {
				t.Fatalf("应拒绝配置 %s", data)
			}
			continue
		}
		checkErr(t, err)
		if cfg.Cores*cfg.ThreadsPerCore != tc.harts || cfg.Svade != tc.svade {
			t.Fatalf("配置 %s 得到 %d 核 × %d 线程，Svade=%v", data, cfg.Cores, cfg.ThreadsPerCore, cfg.Svade)
		}
	}
}

func TestOptionalDevices(t *testing.T) {
	dir := testRoot(t)
	load := func(fields string) (config, error) {
		data := `{"disks":[{"file":"system.img"}]` + fields + `}`
		checkErr(t, dir.WriteFile("config.json", []byte(data), 0600))
		return loadConfig(dir)
	}
	cfg, err := load("")
	checkErr(t, err)
	if cfg.JIT || cfg.PCI || cfg.Display != nil || cfg.Sound != nil || cfg.ConsolePorts != 0 {
		t.Fatal("已有串口机器不应自动增添设备")
	}
	cfg, err = load(`,"jit":true,"pci":true,"display":{"touchscreen":true},"sound":{},"console_ports":20,"android_sensors":true`)
	checkErr(t, err)
	if !cfg.JIT || !cfg.PCI || cfg.ConsolePorts != 20 || !cfg.AndroidSensors || cfg.Display == nil ||
		*cfg.Display != (monitor{GPU: "virtio-gpu", Width: 1280, Height: 720, RefreshHz: 30, Touchscreen: true}) ||
		cfg.Sound == nil || cfg.Sound.Microphone {
		t.Fatal("配置默认值或可选设备错误")
	}
	cfg, err = load(`,"display":{"mode_hz":15,"refresh_hz":12,"renderer":"canvas2d"}`)
	checkErr(t, err)
	if cfg.Display.ModeHz != 15 || cfg.Display.RefreshHz != 12 || cfg.Display.Renderer != "canvas2d" {
		t.Fatal("客机刷新率、浏览器帧率上限和绘制方式应独立配置")
	}
	for _, bad := range []string{`"display":{"width":800}`, `"display":{"gpu":"unknown"}`,
		`"display":{"mode_hz":-1}`, `"display":{"mode_hz":121}`, `"display":{"renderer":"unknown"}`,
		`"display":{"refresh_hz":121}`, `"console_ports":21`, `"android_sensors":true`, `"sound":{"mic":true}`} {
		if _, err := load("," + bad); err == nil {
			t.Fatalf("应拒绝配置 %s", bad)
		}
	}
}

func installFixture(t *testing.T) (*os.Root, config, string) {
	t.Helper()
	dir := testRoot(t)
	cfg, err := loadConfig(dir)
	checkErr(t, err)
	media := filepath.Join(dir.Name(), "install.raw")
	checkErr(t, os.WriteFile(media, make([]byte, 512), 0600))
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
	if m.Net != nil {
		t.Fatal("挂盘失败后不应留下网卡")
	}
	if _, err := dir.Stat("system.img"); !os.IsNotExist(err) {
		t.Fatal("接入失败后不应留下新建空盘")
	}
	cfg.Disks = cfg.Disks[:1]
	checkErr(t, cfg.attach(m, dir, media, nil))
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
	checkErr(t, cfg.attach(m, dir, media, auto))
	if len(m.Disks) != 3 || !m.Disks[0].ReadOnly || m.Disks[1].ReadOnly || !m.Disks[2].ReadOnly {
		t.Fatal("自动安装时应只有系统盘可写")
	}
	if _, err := dir.Stat("data.img"); !os.IsNotExist(err) {
		t.Fatal("自动安装时不应碰额外的数据盘")
	}
	seed, err := readSmall(dir, auto.seed)
	checkErr(t, err)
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
