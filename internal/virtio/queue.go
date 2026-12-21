package virtio

import (
	"encoding/binary"
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

const maxQueue = 128

type request func(*transfer) error

type transfer struct {
	ram   *memory.RAM
	dma   memory.DMA
	chain buffers
}

// 分离式队列的描述符表、可用环和已用环都在客机 RAM 中，驱动写入各自的地址。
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

type buffers []buffer

var le = binary.LittleEndian

// 一条链中驱动提交的内容在前，留给设备填充的空间在后。两者都可能跨描述符。
func (b buffers) split() (buffers, buffers, error) {
	first := len(b)
	for i, part := range b {
		if part.write {
			first = min(first, i)
		} else if first != len(b) {
			return nil, nil, fmt.Errorf("VirtIO 可读描述符排在可写描述符之后")
		}
	}
	return b[:first], b[first:], nil
}

func (b buffers) size() uint64 {
	var n uint64
	for _, part := range b {
		n += uint64(len(part.data))
	}
	return n
}

// 拷贝前检查总长度，避免按客机指定的任意长度分配宿主内存。
func (b buffers) read(limit uint64) ([]byte, error) {
	n := b.size()
	if n > limit {
		return nil, fmt.Errorf("VirtIO 请求过长 %d", n)
	}
	data := make([]byte, 0, n)
	for _, part := range b {
		data = append(data, part.data...)
	}
	return data, nil
}

func (b buffers) write(data []byte) error {
	if uint64(len(data)) > b.size() {
		return fmt.Errorf("VirtIO 响应缓冲区过小")
	}
	for i := range b {
		b[i].written = copy(b[i].data, data)
		data = data[b[i].written:]
	}
	return nil
}

// 显卡会访问独立的帧缓冲，声卡释放流时要处理其他队列。
// 先复制命令再放开描述符的页锁，避免嵌套 DMA 在同一组锁上死锁。
func control(limit, minReply uint64, run func(*memory.RAM, []byte) ([]byte, error)) request {
	return func(t *transfer) error {
		in, out, err := t.chain.split()
		if err != nil {
			return err
		}
		if out.size() < minReply {
			return fmt.Errorf("VirtIO 缺少控制响应缓冲区")
		}
		cmd, err := in.read(limit)
		if err != nil {
			return err
		}
		t.dma.Unlock(t.ram)
		reply, err := run(t.ram, cmd)
		t.dma.Lock(t.ram)
		if err != nil {
			return err
		}
		return out.write(reply)
	}
}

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

func (q *queue) pending(ram *memory.RAM) (int, error) {
	size := uint64(q.size)
	if !q.ready || size == 0 || size > maxQueue || size&(size-1) != 0 {
		return 0, fmt.Errorf("无效的 VirtIO 队列配置")
	}
	if q.desc%16 != 0 || q.avail%2 != 0 || q.used%4 != 0 {
		return 0, fmt.Errorf("VirtIO 队列地址未对齐")
	}
	// 先校验三个表的范围。读写环时只短暂锁住相应的页，磁盘 I/O 不持有环的锁。
	if _, err := ram.Range(q.desc, size*16); err != nil {
		return 0, err
	}
	if _, err := ram.Range(q.avail, 4+size*2); err != nil {
		return 0, err
	}
	if _, err := ram.Range(q.used, 4+size*8); err != nil {
		return 0, err
	}
	end := uint16(ram.ReadMapped(q.avail+2, 2))
	if uint64(end-q.next) > size {
		return 0, fmt.Errorf("VirtIO 可用请求数超过队列容量")
	}
	return int(end - q.next), nil
}

func (d *Device) consume(ram *memory.RAM, index uint32, limit int, handle request) error {
	q := &d.regs.queues[index]
	n, err := q.pending(ram)
	if err != nil {
		return err
	}
	for range min(n, limit) {
		slot := uint64(q.next) % uint64(q.size)
		id := uint16(ram.ReadMapped(q.avail+4+slot*2, 2))
		t := transfer{ram: ram}
		t.chain, err = q.chain(ram, &t.dma, id)
		if err != nil {
			return err
		}
		t.dma.Lock(ram)
		err = handle(&t)
		// 未使用的缓冲区不能使 LR 保留失效，出错前的部分写入仍然有效。
		var n uint32
		for _, buf := range t.chain {
			ram.MarkWritten(buf.addr, uint64(buf.written))
			n += uint32(buf.written)
		}
		t.dma.Unlock(ram)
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
