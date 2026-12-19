package machine

import (
	"crypto/rand"
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/fdt"
)

// DeviceTree 和总线共用地址、IRQ 与容量。phandle 1、2、3 依次引用 CPU 中断控制器、PLIC 和关机寄存器。
func (m *Machine) DeviceTree(args string, initrdStart, initrdEnd uint64) []byte {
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
	t.String("model", m.CPU.Name)

	t.Begin("chosen")
	t.String("stdout-path", fmt.Sprintf("/soc/serial@%x", m.UART.Base))
	t.String("bootargs", args)
	// 固件把本次上电的随机种子交给内核，避免每次启动使用相同初始状态。
	var seed [32]byte
	rand.Read(seed[:])
	t.Property("rng-seed", seed[:])
	if initrdEnd > initrdStart {
		t.Cells("linux,initrd-start", uint32(initrdStart>>32), uint32(initrdStart))
		t.Cells("linux,initrd-end", uint32(initrdEnd>>32), uint32(initrdEnd))
	}
	t.End()
	node("memory", m.RAM.Base, uint64(len(m.RAM.Data)), "")
	t.String("device_type", "memory")
	t.End()

	t.Begin("cpus")
	t.Cells("#address-cells", 1)
	t.Cells("#size-cells", 0)
	t.Cells("timebase-frequency", Timebase)
	t.Begin("cpu@0")
	t.String("device_type", "cpu")
	t.String("compatible", "riscv")
	t.String("riscv,isa", "rv64imafdc_zicsr_zifencei_zicntr")
	t.String("riscv,isa-base", "rv64i")
	t.String("riscv,isa-extensions", "i\x00m\x00a\x00f\x00d\x00c\x00zicsr\x00zifencei\x00zicntr")
	t.String("mmu-type", "riscv,sv39")
	t.Cells("reg", uint32(m.CPU.HartID))
	t.String("status", "okay")
	t.Begin("interrupt-controller")
	t.String("compatible", "riscv,cpu-intc")
	t.Cells("interrupt-controller")
	t.Cells("#interrupt-cells", 1)
	t.Cells("#address-cells", 0)
	t.Cells("phandle", 1)
	t.End()
	t.End()
	t.End()

	t.Begin("soc")
	t.String("compatible", "simple-bus")
	t.Cells("#address-cells", 2)
	t.Cells("#size-cells", 2)
	t.Cells("ranges")
	node("clint", m.CLINT.Base, clintSize, "riscv,clint0")
	t.Cells("interrupts-extended", 1, 3, 1, 7)
	t.End()
	node("plic", m.PLIC.Base, plicSize, "sifive,plic-1.0.0\x00riscv,plic0")
	t.Cells("#address-cells", 0)
	t.Cells("#interrupt-cells", 1)
	t.Cells("interrupt-controller")
	t.Cells("interrupts-extended", 1, 11, 1, 9)
	t.Cells("riscv,ndev", 63)
	t.Cells("phandle", 2)
	t.End()
	node("serial", m.UART.Base, uartSize, "ns16550a")
	t.Cells("clock-frequency", 1843200)
	t.Cells("current-speed", 115200)
	t.Cells("interrupt-parent", 2)
	t.Cells("interrupts", m.UART.IRQ)
	t.End()
	for _, disk := range m.Disks {
		node("virtio_mmio", disk.Base, virtioSize, "virtio,mmio")
		t.Cells("interrupt-parent", 2)
		t.Cells("interrupts", disk.IRQ)
		t.End()
	}
	// OpenSBI 用这个 SiFive 寄存器响应关机请求。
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
	t.End() // /
	return t.Bytes()
}
