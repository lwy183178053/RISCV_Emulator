package virtio

import (
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

type registers struct {
	featureSel, driverSel, queueSel uint32
	driver                          [2]uint32
	status, interrupt               uint32
	queue                           queue
}

func (b *Block) features() uint32 {
	flags := uint32(1<<2 | 1<<9) // SEG_MAX、FLUSH
	if b.ReadOnly {
		flags |= 1 << 5
	}
	return flags
}

// MMIO 寄存器宽 32 位，0x100 之后为按字节编址的块设备配置。
func (b *Block) Access(ram *memory.RAM, offset uint64, size int, v uint32, write bool) (uint64, error) {
	if offset >= 0x100 {
		if write || size != 1 && size != 2 && size != 4 && size != 8 || offset > 0x140-uint64(size) {
			return 0, fmt.Errorf("无效的 VirtIO 配置访问 %#x", offset)
		}
		var config [64]byte
		le.PutUint64(config[:], b.SizeBytes/sectorSize)
		le.PutUint32(config[12:], maxQueue-2)
		var value uint64
		for i := range size {
			value |= uint64(config[offset-0x100+uint64(i)]) << (8 * i)
		}
		return value, nil
	}
	if size != 4 || offset%4 != 0 {
		return 0, fmt.Errorf("VirtIO 寄存器要求对齐的 32 位访问")
	}
	r := &b.regs
	q := &r.queue
	if !write {
		switch offset {
		case 0:
			return 0x74726976, nil // "virt"
		case 4:
			return 2, nil
		case 8:
			return 2, nil // 块设备
		case 12:
			return 0x34365652, nil // "RV64"
		case 0x10:
			if r.featureSel == 0 {
				return uint64(b.features()), nil
			}
			if r.featureSel == 1 {
				return 1, nil // VIRTIO_F_VERSION_1
			}
		case 0x34:
			if r.queueSel == 0 {
				return maxQueue, nil
			}
		case 0x44:
			if r.queueSel == 0 && q.ready {
				return 1, nil
			}
		case 0x60:
			return uint64(r.interrupt), nil
		case 0x70:
			return uint64(r.status), nil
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
		if v == 0 && r.status&4 != 0 {
			return 0, b.notify(ram)
		}
	case 0x64:
		r.interrupt &^= v
	case 0x70:
		if v == 0 {
			*r = registers{}
			return 0, nil
		}
		if v&8 != 0 && (r.driver[1] != 1 || r.driver[0]&^b.features() != 0) {
			v &^= 8
		}
		r.status = v
	default:
		if r.queueSel != 0 {
			return 0, nil
		}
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
