package virtio

import "github.com/lwy183178053/RISCV_Emulator/internal/memory"

// 现代 VirtIO PCI。一个 32 位、不可预取的 BAR0 放下全部寄存器。
const (
	BARSize   = 4096
	pciNotify = 0x100
	pciISR    = 0x200
	pciDevice = 0x300
	pciCfgCap = 0x84
)

func (d *Device) EnablePCI(base uint64) {
	d.Base = base
	c := new([256]byte)
	d.pci = c
	le.PutUint16(c[:], 0x1af4)
	le.PutUint16(c[2:], uint16(0x1040+d.id))
	c[6], c[8], c[0x34] = 0x10, 1, 0x40 // Capabilities List、非过渡设备版本、首项偏移
	class := map[uint32]uint16{1: 0x0200, 2: 0x0180, 3: 0x0780, 4: 0x0880, 16: 0x0380, 18: 0x0980, 25: 0x0401}
	le.PutUint16(c[10:], class[d.id])
	le.PutUint32(c[0x10:], uint32(base))
	copy(c[0x2c:], c[:4])
	c[0x3c], c[0x3d] = byte(d.IRQ), 1 // INTA，实际路由来自设备树

	capability := func(at, next, length, kind byte, offset, size uint32) {
		copy(c[at:], []byte{9, next, length, kind}) // PCI_CAP_ID_VNDR，bar=0
		le.PutUint32(c[at+8:], offset)
		le.PutUint32(c[at+12:], size)
	}
	capability(0x40, 0x50, 16, 1, 0, 56) // common_cfg
	capability(0x50, 0x64, 20, 2, pciNotify, uint32(len(d.handlers))*4)
	le.PutUint32(c[0x60:], 4) // 每个队列的通知地址间隔 4 字节
	if d.id == 4 {            // 熵源没有专属配置区
		capability(0x64, pciCfgCap, 16, 3, pciISR, 1)
	} else {
		capability(0x64, 0x74, 16, 3, pciISR, 1)
		capability(0x74, pciCfgCap, 16, 4, pciDevice, uint32(len(d.config)))
	}
	capability(pciCfgCap, 0, 20, 5, 0, 0) // 允许通过 PCI 配置空间间接访问 BAR
}

// PCIConfig 由主桥解码 ECAM 后调用。仅实现标准配置头和 VirtIO capability。
func (d *Device) PCIConfig(ram *memory.RAM, off uint64, size int, v uint64, write bool) (uint64, error) {
	c := d.pci
	if c == nil || (size != 1 && size != 2 && size != 4) || off%uint64(size) != 0 || off >= uint64(len(c)) {
		return 0, nil
	}
	if off == pciCfgCap+16 {
		offset, n := uint64(le.Uint32(c[pciCfgCap+8:])), le.Uint32(c[pciCfgCap+12:])
		if c[pciCfgCap+4] != 0 || (n != 1 && n != 2 && n != 4) || int(n) > size {
			return 0, nil
		}
		return d.pciRegister(ram, offset, int(n), v, write)
	}
	if write {
		for i := off; i < off+uint64(size); i++ {
			switch {
			case i == 4:
				c[i] = byte(v) & 6 // Memory Space、Bus Master
			case i == 5:
				c[i] = byte(v) & 4 // INTx Disable
			case i >= 0x10 && i < 0x14, i == 0x3c, i == pciCfgCap+4, i >= pciCfgCap+8 && i < pciCfgCap+16:
				c[i] = byte(v)
			}
			v >>= 8
		}
		// 固件写入全 1 再读回掩码，借此计算 BAR 大小和对齐。
		d.Base = uint64(le.Uint32(c[0x10:])) &^ (BARSize - 1)
		le.PutUint32(c[0x10:], uint32(d.Base))
		return 0, nil
	}
	c[6] = 0x10
	if d.regs.interrupt != 0 {
		c[6] |= 8 // Interrupt Status 与 ISR 一致，屏蔽 INTx 不清除挂起状态
	}
	var result uint64
	for i := range size {
		result |= uint64(c[off+uint64(i)]) << (8 * i)
	}
	return result, nil
}

func (d *Device) PCIEnabled() bool { return d.pci != nil && d.pci[4]&2 != 0 }

func (d *Device) AccessBAR(ram *memory.RAM, off uint64, size int, v uint64, write bool) (uint64, error) {
	if !d.PCIEnabled() {
		return 0, nil
	}
	return d.pciRegister(ram, off, size, v, write)
}

func (d *Device) pciRegister(ram *memory.RAM, off uint64, size int, v uint64, write bool) (uint64, error) {
	if (size != 1 && size != 2 && size != 4 && size != 8) || off%uint64(size) != 0 {
		return 0, nil
	}
	v &= ^uint64(0) >> (64 - 8*size)
	switch {
	case off < 56:
		return d.common(off, size, v, write), nil
	case off-pciNotify < uint64(len(d.handlers))*4 && write && (size == 2 || size == 4):
		if v*4 == off-pciNotify {
			return 0, d.notify(ram, uint32(v))
		}
	case off == pciISR && !write && size == 1:
		isr := d.regs.interrupt
		d.regs.interrupt = 0 // INTx 通过读取 ISR 应答
		return uint64(isr), nil
	case off-pciDevice < uint64(len(d.config)):
		return d.Access(ram, 0x100+off-pciDevice, size, uint32(v), write)
	}
	return 0, nil
}

// virtio_pci_common_cfg，各字段按规范的 1、2、4 字节宽度访问。
func (d *Device) common(off uint64, size int, v uint64, write bool) uint64 {
	r := &d.regs
	switch {
	case off == 0 && size == 4:
		if write {
			r.featureSel = uint32(v)
		}
		return uint64(r.featureSel)
	case off == 4 && size == 4:
		return d.featureBits()
	case off == 8 && size == 4:
		if write {
			r.driverSel = uint32(v)
		}
		return uint64(r.driverSel)
	case off == 12 && size == 4 && r.driverSel < 2:
		if write {
			r.driver[r.driverSel] = uint32(v)
		}
		return uint64(r.driver[r.driverSel])
	case (off == 16 || off == 26) && size == 2:
		return 0xffff // 不提供 MSI-X
	case off == 18 && size == 2:
		return uint64(len(d.handlers))
	case off == 20 && size == 1:
		if write {
			d.setStatus(uint32(v))
		}
		return uint64(r.status)
	case off == 21 && size == 1:
		return uint64(byte(d.generation))
	case off == 22 && size == 2:
		if write {
			r.queueSel = uint32(v)
		}
		return uint64(r.queueSel)
	}
	if r.queueSel >= uint32(len(d.handlers)) {
		return 0
	}
	q := &r.queues[r.queueSel]
	switch {
	case off == 24 && size == 2:
		if write && !q.ready && v <= maxQueue && v&(v-1) == 0 {
			q.size = uint32(v)
		}
		if q.size == 0 {
			return maxQueue
		}
		return uint64(q.size)
	case off == 28 && size == 2:
		if write && v == 1 {
			if q.size == 0 {
				q.size = maxQueue
			}
			q.ready = true
		}
		if q.ready {
			return 1
		}
	case off == 30 && size == 2:
		return uint64(r.queueSel)
	case off >= 32 && off < 56 && (size == 4 || size == 8):
		addr := [...]*uint64{&q.desc, &q.avail, &q.used}[(off-32)/8]
		if write && !q.ready {
			if size == 8 {
				*addr = v
			} else {
				*addr = part(*addr, off, uint32(v))
			}
		}
		if size == 4 {
			return uint64(uint32(*addr >> (off % 8 * 8)))
		}
		return *addr
	}
	return 0
}
