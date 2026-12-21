package machine

import (
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/fdt"
	"github.com/lwy183178053/RISCV_Emulator/internal/virtio"
)

const (
	pciECAM     = 0x30000000
	pciECAMSize = 1 << 20 // 一条总线，32 个槽，每槽 8 个功能，每个功能 4 KiB
	pciBase     = 0x40000000
	pciSize     = 256 << 20
)

// EnablePCI 在上电前选择 PCI 总线。每台设备只出现在一种传输接口上。
func (m *Machine) EnablePCI() {
	if m.pci {
		return
	}
	m.pci = true
	for slot, d := range m.devices {
		if d != nil {
			m.attach(slot, d)
		}
	}
}

func (b *board) pciAccess(addr uint64, size int, v uint64, write bool) (uint64, error) {
	if size != 1 && size != 2 && size != 4 && size != 8 {
		return 0, fmt.Errorf("无效的 PCI 访问宽度 %d", size)
	}
	if off := addr - pciECAM; off < pciECAMSize {
		// bus 0，device 从 1 开始，每个设备只有 function 0。
		slot := (off >> 15) - 1
		if slot < uint64(len(b.devices)) && off&0x7000 == 0 && b.devices[slot] != nil {
			return b.devices[slot].PCIConfig(&b.RAM, off&0xfff, size, v, write)
		}
	} else {
		// BAR 地址由固件或内核分配，可能与上电时不同。
		for _, d := range b.devices {
			if d != nil && addr-d.Base < virtio.BARSize && d.PCIEnabled() {
				return d.AccessBAR(&b.RAM, addr-d.Base, size, v, write)
			}
		}
	}
	// PCI 枚举会读取所有空槽，未命中时所有数据线为 1。
	return ^uint64(0) >> (64 - 8*size), nil
}

func (m *Machine) pciNode(t *fdt.Tree) {
	t.Begin(fmt.Sprintf("pci@%x", pciECAM))
	t.String("compatible", "pci-host-ecam-generic")
	t.String("device_type", "pci")
	t.Cells("#address-cells", 3)
	t.Cells("#size-cells", 2)
	t.Cells("#interrupt-cells", 1)
	t.Cells("linux,pci-domain", 0)
	t.Cells("bus-range", 0, 0)
	t.Cells("reg", 0, pciECAM, 0, pciECAMSize)
	t.Cells("ranges", 0x02000000, 0, pciBase, 0, pciBase, 0, pciSize)
	t.Cells("dma-coherent")
	// 每个 INTA 单独接入 PLIC。设备号在 PCI 地址单元的第 15..11 位。
	var interrupts []uint32
	for slot, d := range m.devices {
		if d != nil {
			interrupts = append(interrupts, uint32(slot+1)<<11, 0, 0, 1, 2, d.IRQ)
		}
	}
	if len(interrupts) != 0 {
		t.Cells("interrupt-map-mask", 0xf800, 0, 0, 7)
		t.Cells("interrupt-map", interrupts...)
	}
	t.End()
}
