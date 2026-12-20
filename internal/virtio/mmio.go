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

// 磁盘和网卡共享 MMIO 寄存器及队列处理，只定义各自的配置和请求。
type Device struct {
	Base         uint64
	IRQ          uint32
	id, features uint32
	config       [64]byte
	generation   uint32
	handlers     []request // 按队列编号排列。接收队列由外部数据触发。
	regs         registers
}

func (d *Device) Interrupt() bool { return d.regs.interrupt != 0 }

type registers struct {
	featureSel, driverSel, queueSel uint32
	driver                          [2]uint32
	status, interrupt               uint32
	queues                          [2]queue
}

// MMIO 寄存器宽 32 位。从 0x100 起可以按 1、2、4、8 字节读取设备配置。
func (d *Device) Access(ram *memory.RAM, offset uint64, size int, v uint32, write bool) (uint64, error) {
	if offset >= 0x100 {
		start := offset - 0x100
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
			if r.featureSel == 0 {
				return uint64(d.features), nil
			}
			if r.featureSel == 1 {
				return 1, nil // VIRTIO_F_VERSION_1
			}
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
		if v < count && r.status&driverOK != 0 && d.handlers[v] != nil {
			return 0, d.consume(ram, v, maxQueue, d.handlers[v])
		}
	case 0x64:
		r.interrupt &^= v
	case 0x70:
		if v == 0 {
			*r = registers{}
			return 0, nil
		}
		if v&featuresOK != 0 && (r.driver[1] != 1 || r.driver[0]&^d.features != 0) {
			v &^= featuresOK
		}
		r.status = v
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
