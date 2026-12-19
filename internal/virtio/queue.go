package virtio

import (
	"encoding/binary"
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

const maxQueue = 128

type request func([]buffer) (uint32, error)

// split virtqueue 在客户机 RAM 中有三个区域，地址由驱动通过 MMIO 写入。
type queue struct {
	size              uint32
	ready             bool
	desc, avail, used uint64
	next              uint16
}

type buffer struct {
	data  []byte
	write bool // 设备能否写入这段客户机内存
}

var le = binary.LittleEndian

func (q *queue) chain(ram *memory.RAM, table []byte, id uint16) ([]buffer, error) {
	var list []buffer
	for len(list) < int(q.size) {
		if uint32(id) >= q.size {
			return nil, fmt.Errorf("描述符索引越界 %d", id)
		}
		d := table[int(id)*16:]
		addr, length := le.Uint64(d), le.Uint32(d[8:])
		data, err := ram.Range(addr, uint64(length))
		if err != nil {
			return nil, err
		}
		flags := le.Uint16(d[12:])
		if flags&4 != 0 {
			return nil, fmt.Errorf("未协商间接描述符")
		}
		list = append(list, buffer{data, flags&2 != 0})
		if flags&1 == 0 {
			return list, nil
		}
		id = le.Uint16(d[14:])
	}
	return nil, fmt.Errorf("VirtIO 描述符链循环")
}

// 磁盘和发送队列一次处理全部请求。网卡每收到一帧只取一条接收链。
func (d *Device) consume(ram *memory.RAM, index uint32, limit int, handle request) error {
	q := &d.regs.queues[index]
	size := uint64(q.size)
	if !q.ready || size == 0 || size > maxQueue || size&(size-1) != 0 || q.desc%16 != 0 || q.avail%2 != 0 || q.used%4 != 0 {
		return fmt.Errorf("无效的 VirtIO 队列配置")
	}
	table, err := ram.Range(q.desc, size*16)
	if err != nil {
		return err
	}
	avail, err := ram.Range(q.avail, 4+size*2)
	if err != nil {
		return err
	}
	used, err := ram.Range(q.used, 4+size*8)
	if err != nil {
		return err
	}
	end := le.Uint16(avail[2:])
	if uint64(end-q.next) > size {
		return fmt.Errorf("VirtIO 可用请求数超过队列容量")
	}
	for q.next != end && limit > 0 {
		limit--
		slot := uint64(q.next) % size
		id := le.Uint16(avail[4+slot*2:])
		chain, err := q.chain(ram, table, id)
		if err != nil {
			return err
		}
		n, err := handle(chain)
		if err != nil {
			return err
		}
		le.PutUint32(used[4+slot*8:], uint32(id))
		le.PutUint32(used[8+slot*8:], n)
		q.next++
		le.PutUint16(used[2:], q.next)
		ram.Writes++ // DMA 也会使 LR/SC 保留失效
		if le.Uint16(avail)&1 == 0 {
			d.regs.interrupt |= irqUsed
		}
	}
	return nil
}
