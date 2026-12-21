package virtio

import (
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

const (
	driverOK   = 1 << 2 // 驱动已完成初始化
	featuresOK = 1 << 3 // 请求确认协商的特性
	irqUsed    = 1      // 队列中有已完成的请求
	irqConfig  = 2      // 设备配置发生改变
)

// MMIO 和 PCI 共用设备状态、功能协商、配置空间和分离式队列。
type Device struct {
	Base         uint64
	IRQ          uint32
	pci          *[256]byte // 仅 PCI 设备有标准配置头和 capability 链
	id, features uint32
	config       [136]byte // 输入设备的 8 字节选择头和 128 字节数据
	generation   uint32
	configWrite  func(offset uint64, size int, value uint32) bool
	reset        func()
	handlers     []request               // nil 表示由外部事件或时钟驱动
	flush        func(*memory.RAM) error // 一条队列收到请求后，另一条队列可能有异步响应。
	regs         registers
}

func (d *Device) Interrupt() bool {
	return d.regs.interrupt != 0 && (d.pci == nil || d.pci[5]&4 == 0) // INTx Disable
}

func (d *Device) dmaEnabled() bool {
	return d.regs.status&driverOK != 0 && (d.pci == nil || d.pci[4]&4 != 0) // Bus Master
}

type registers struct {
	featureSel, driverSel, queueSel uint32
	driver                          [2]uint32
	status, interrupt               uint32
	queues                          []queue
}

func (d *Device) initQueues(handlers ...request) {
	d.handlers = handlers
	d.regs.queues = make([]queue, len(handlers))
}

func (d *Device) featureBits() uint64 {
	switch d.regs.featureSel {
	case 0:
		return uint64(d.features)
	case 1:
		return 1 // VIRTIO_F_VERSION_1
	}
	return 0
}

func (d *Device) setStatus(v uint32) {
	r := &d.regs
	if v == 0 {
		clear(r.queues)
		*r = registers{queues: r.queues}
		if d.reset != nil {
			d.reset()
		}
		return
	}
	if v&featuresOK != 0 && (r.driver[1] != 1 || r.driver[0]&^d.features != 0) {
		v &^= featuresOK
	}
	r.status = v
}

func (d *Device) notify(ram *memory.RAM, index uint32) error {
	if index >= uint32(len(d.handlers)) || !d.dmaEnabled() {
		return nil
	}
	if f := d.handlers[index]; f != nil {
		if err := d.consume(ram, index, maxQueue, f); err != nil {
			return err
		}
	}
	if d.flush != nil {
		return d.flush(ram)
	}
	return nil
}

// MMIO 寄存器宽 32 位。从 0x100 起可以按 1、2、4、8 字节读取设备配置。
func (d *Device) Access(ram *memory.RAM, offset uint64, size int, v uint32, write bool) (uint64, error) {
	if offset >= 0x100 {
		start := offset - 0x100
		if write && d.configWrite != nil && d.configWrite(start, size, v) {
			return 0, nil
		}
		validSize := size == 1 || size == 2 || size == 4 || size == 8
		if write || !validSize || start > uint64(len(d.config)-size) {
			return 0, fmt.Errorf("无效的 VirtIO 配置访问 %#x", offset)
		}
		var value uint64
		for i := range size {
			value |= uint64(d.config[start+uint64(i)]) << (8 * i)
		}
		return value, nil
	}
	if size != 4 || offset%4 != 0 {
		return 0, fmt.Errorf("VirtIO 寄存器要求对齐的 32 位访问")
	}
	r := &d.regs
	count := uint32(len(d.handlers))
	if !write {
		switch offset {
		case 0:
			return 0x74726976, nil // "virt"
		case 4:
			return 2, nil
		case 8:
			return uint64(d.id), nil
		case 12:
			return 0x34365652, nil // "RV64"
		case 0x10:
			return d.featureBits(), nil
		case 0x34:
			if r.queueSel < count {
				return maxQueue, nil
			}
		case 0x44:
			if r.queueSel < count && r.queues[r.queueSel].ready {
				return 1, nil
			}
		case 0x60:
			return uint64(r.interrupt), nil
		case 0x70:
			return uint64(r.status), nil
		case 0xb0, 0xb4:
			// 没有共享内存窗口。Linux 显卡驱动将全 1 识别为不存在的区域。
			return 0xffffffff, nil
		case 0xfc:
			return uint64(d.generation), nil
		}
		return 0, nil
	}
	switch offset {
	case 0x14:
		r.featureSel = v
	case 0x20:
		if r.driverSel < 2 {
			r.driver[r.driverSel] = v
		}
	case 0x24:
		r.driverSel = v
	case 0x30:
		r.queueSel = v
	case 0x50:
		return 0, d.notify(ram, v)
	case 0x64:
		r.interrupt &^= v
	case 0x70:
		d.setStatus(v)
	default:
		if r.queueSel >= count {
			return 0, nil
		}
		q := &r.queues[r.queueSel]
		switch offset {
		case 0x38:
			q.size = v
		case 0x44:
			q.ready = v&1 != 0
		case 0x80, 0x84:
			q.desc = part(q.desc, offset, v)
		case 0x90, 0x94:
			q.avail = part(q.avail, offset, v)
		case 0xa0, 0xa4:
			q.used = part(q.used, offset, v)
		}
	}
	return 0, nil
}

func part(old, offset uint64, v uint32) uint64 {
	shift := offset % 8 * 8
	return old&^(uint64(0xffffffff)<<shift) | uint64(v)<<shift
}
