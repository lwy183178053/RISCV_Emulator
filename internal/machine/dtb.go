package machine

import (
	"crypto/rand"
	"fmt"
	"strings"

	"github.com/lwy183178053/RISCV_Emulator/internal/fdt"
)

// DeviceTree 和总线共用地址、IRQ 与容量。phandle 2 和 3 分别引用 PLIC 和电源寄存器。
func (m *Machine) DeviceTree() []byte {
	var t fdt.Tree
	node := func(name string, addr, size uint64, compat string) {
		t.Begin(fmt.Sprintf("%s@%x", name, addr))
		if compat != "" {
			t.String("compatible", compat)
		}
		t.Cells("reg", uint32(addr>>32), uint32(addr), uint32(size>>32), uint32(size))
	}
	t.Begin("")
	t.Cells("#address-cells", 2)
	t.Cells("#size-cells", 2)
	t.String("compatible", "rvemu,virt")
	t.String("model", m.Model)

	// 直接扫描启动盘，避免在解释器里空转等待 U-Boot 倒计时。
	t.Begin("config")
	t.Cells("bootdelay", 0)
	t.End()

	t.Begin("chosen")
	t.String("stdout-path", fmt.Sprintf("/soc/serial@%x", m.UART.Base))
	// 固件把本次上电的随机种子交给内核，避免每次启动使用相同初始状态。
	var seed [32]byte
	rand.Read(seed[:])
	t.Property("rng-seed", seed[:])
	t.End()
	node("memory", m.RAM.Base, uint64(len(m.RAM.Data)), "")
	t.String("device_type", "memory")
	t.End()

	t.Begin("cpus")
	t.Cells("#address-cells", 1)
	t.Cells("#size-cells", 0)
	t.Cells("timebase-frequency", Timebase)
	// 每个 hart 占用一对编号，分别供 cpu-map 和中断控制器引用。
	cpuRef := func(id int) uint32 { return uint32(4 + 2*id) }
	ext := "zicsr_zifencei_zicntr_zihpm_zihintpause_zihintntl_zicond_zimop_zicbom_zicbop_zicboz_" +
		"zawrs_zba_zbb_zbs_zca_zcb_zcd_zcmop_zfa_zfhmin_zvbb_zvfhmin_zvl128b_" +
		"smstateen_sscofpmf_ssnpm_ssstateen_sstc_supm_svinval_svnapot_svpbmt"
	if !m.HardwareAD {
		ext += "_svade"
	}
	isaList := "i\x00m\x00a\x00f\x00d\x00c\x00b\x00v\x00h\x00" + strings.ReplaceAll(ext, "_", "\x00")
	var clintIRQs, plicIRQs []uint32
	for id := range m.Harts {
		intc := cpuRef(id) + 1
		clintIRQs = append(clintIRQs, intc, 3, intc, 7)
		plicIRQs = append(plicIRQs, intc, 11, intc, 9)
		t.Begin(fmt.Sprintf("cpu@%x", id))
		t.Cells("phandle", cpuRef(id))
		t.String("device_type", "cpu")
		t.String("compatible", "riscv")
		t.String("riscv,isa", "rv64imafdcbvh_"+ext)
		t.String("riscv,isa-base", "rv64i")
		t.String("riscv,isa-extensions", isaList)
		t.Cells("riscv,cbom-block-size", 64)
		t.Cells("riscv,cbop-block-size", 64)
		t.Cells("riscv,cboz-block-size", 64)
		t.String("mmu-type", "riscv,sv39")
		t.Cells("reg", uint32(id))
		t.String("status", "okay")
		t.Begin("interrupt-controller")
		t.String("compatible", "riscv,cpu-intc")
		t.Cells("interrupt-controller")
		t.Cells("#interrupt-cells", 1)
		t.Cells("#address-cells", 0)
		t.Cells("phandle", intc)
		t.End()
		t.End()
	}

	t.Begin("cpu-map")
	t.Begin("cluster0")
	for core := range len(m.Harts) / m.ThreadsPerCore {
		t.Begin(fmt.Sprintf("core%d", core))
		if m.ThreadsPerCore == 1 {
			t.Cells("cpu", cpuRef(core))
		} else {
			for thread := range m.ThreadsPerCore {
				t.Begin(fmt.Sprintf("thread%d", thread))
				t.Cells("cpu", cpuRef(core*m.ThreadsPerCore+thread))
				t.End()
			}
		}
		t.End()
	}
	t.End() // cluster0
	t.End() // cpu-map
	t.End() // cpus

	t.Begin("soc")
	t.String("compatible", "simple-bus")
	t.Cells("#address-cells", 2)
	t.Cells("#size-cells", 2)
	t.Cells("ranges")
	node("clint", m.CLINT.Base, clintSize, "riscv,clint0")
	t.Cells("interrupts-extended", clintIRQs...)
	t.End()
	node("plic", m.PLIC.Base, plicSize, "sifive,plic-1.0.0\x00riscv,plic0")
	t.Cells("#address-cells", 0)
	t.Cells("#interrupt-cells", 1)
	t.Cells("interrupt-controller")
	t.Cells("interrupts-extended", plicIRQs...)
	t.Cells("riscv,ndev", 63)
	t.Cells("phandle", 2)
	t.End()
	node("serial", m.UART.Base, uartSize, "ns16550a")
	t.Cells("clock-frequency", 1843200)
	t.Cells("current-speed", 115200)
	t.Cells("interrupt-parent", 2)
	t.Cells("interrupts", m.UART.IRQ)
	t.End()
	node("rtc", rtcBase, 0x1000, "google,goldfish-rtc")
	t.Cells("interrupt-parent", 2)
	t.Cells("interrupts", rtcIRQ)
	t.End()
	if m.pci {
		m.pciNode(&t)
	} else {
		for _, d := range m.devices {
			if d == nil {
				continue
			}
			node("virtio_mmio", d.Base, virtioSize, "virtio,mmio")
			t.Cells("interrupt-parent", 2)
			t.Cells("interrupts", d.IRQ)
			t.End()
		}
	}
	// OpenSBI 用这个 SiFive 寄存器处理关机和复位。
	node("test", powerBase, 0x1000, "sifive,test1\x00sifive,test0\x00syscon")
	t.Cells("phandle", 3)
	t.End()
	t.End() // soc
	t.Begin("poweroff")
	t.String("compatible", "syscon-poweroff")
	t.Cells("regmap", 3)
	t.Cells("offset", 0)
	t.Cells("value", 0x5555)
	t.End()
	t.Begin("reboot")
	t.String("compatible", "syscon-reboot")
	t.Cells("regmap", 3)
	t.Cells("offset", 0)
	t.Cells("value", 0x7777)
	t.End()
	t.End() // /
	return t.Bytes()
}
