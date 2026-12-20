package virtio

import (
	"encoding/binary"
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

const maxQueue = 128

type request func([]buffer) error

// 分离式队列的描述符表、可用环和已用环都在客机 RAM 中，驱动通过 MMIO 写入各自的地址。
type queue struct {
	size              uint32
	ready             bool
	desc, avail, used uint64
	next              uint16
}

type buffer struct {
	data    []byte
	addr    uint64
	write   bool // 设备能否写入这段客机内存
	written int  // 从起始地址实际写入的字节数
}

var le = binary.LittleEndian

func (q *queue) chain(ram *memory.RAM, dma *memory.DMA, id uint16) ([]buffer, error) {
	var list []buffer
	for len(list) < int(q.size) {
		if uint32(id) >= q.size {
			return nil, fmt.Errorf("描述符索引越界 %d", id)
		}
		desc := q.desc + uint64(id)*16
		addr := ram.ReadMapped(desc, 8)
		meta := ram.ReadMapped(desc+8, 8)
		data, err := ram.MapDMA(dma, addr, meta&0xffffffff)
		if err != nil {
			return nil, err
		}
		flags := uint16(meta >> 32)
		if flags&4 != 0 {
			return nil, fmt.Errorf("未协商间接描述符")
		}
		list = append(list, buffer{data: data, addr: addr, write: flags&2 != 0})
		if flags&1 == 0 {
			return list, nil
		}
		id = uint16(meta >> 48)
	}
	return nil, fmt.Errorf("VirtIO 描述符链循环")
}

// 磁盘和发送队列一次处理全部请求。网卡每收到一帧只取一条接收链。
func (d *Device) consume(ram *memory.RAM, index uint32, limit int, handle request) error {
	q := &d.regs.queues[index]
	size := uint64(q.size)
	if !q.ready || size == 0 || size > maxQueue || size&(size-1) != 0 {
		return fmt.Errorf("无效的 VirtIO 队列配置")
	}
	if q.desc%16 != 0 || q.avail%2 != 0 || q.used%4 != 0 {
		return fmt.Errorf("VirtIO 队列地址未对齐")
	}
	// 先校验三个表的范围。读写环时只短暂锁住相应的页，磁盘 I/O 不持有环的锁。
	if _, err := ram.Range(q.desc, size*16); err != nil {
		return err
	}
	if _, err := ram.Range(q.avail, 4+size*2); err != nil {
		return err
	}
	if _, err := ram.Range(q.used, 4+size*8); err != nil {
		return err
	}
	end := uint16(ram.ReadMapped(q.avail+2, 2))
	if uint64(end-q.next) > size {
		return fmt.Errorf("VirtIO 可用请求数超过队列容量")
	}
	for q.next != end && limit > 0 {
		limit--
		slot := uint64(q.next) % size
		id := uint16(ram.ReadMapped(q.avail+4+slot*2, 2))
		var dma memory.DMA
		chain, err := q.chain(ram, &dma, id)
		if err != nil {
			return err
		}
		dma.Lock(ram)
		err = handle(chain)
		// 未使用的缓冲区不能使 LR 保留失效，出错前的部分写入仍然有效。
		var n uint32
		for _, buf := range chain {
			ram.MarkWritten(buf.addr, uint64(buf.written))
			n += uint32(buf.written)
		}
		dma.Unlock(ram)
		if err != nil {
			return err
		}
		// 最后发布 used.idx，驱动看到新索引时数据和完成项已经可见。
		ram.WriteMapped(q.used+4+slot*8, 4, uint64(id))
		ram.WriteMapped(q.used+8+slot*8, 4, uint64(n))
		q.next++
		ram.WriteMapped(q.used+2, 2, uint64(q.next))
		if ram.ReadMapped(q.avail, 2)&1 == 0 {
			d.regs.interrupt |= irqUsed
		}
	}
	return nil
}
