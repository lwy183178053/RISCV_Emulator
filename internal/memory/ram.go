package memory

import (
	"encoding/binary"
	"fmt"
)

// RAM 表示一段连续的物理内存。容量为 len(Data) 字节。
// 例如 Base 为 0x80000000 时，物理地址 0x80000008 对应 Data[8]。
type RAM struct {
	Base     uint64
	Data     []byte
	shared   *sharedRAM
	parallel bool // 本轮是否有多个 hart 同时访问 RAM
	reserved reservations
}

// RAM 由一个 hart 独占时，不需要额外的取指副本和跨 hart 保留记录。
func (r *RAM) SingleHart() bool { return r.shared == nil }

// 先减后比较，避免地址加长度溢出。越界时返回 nil。
func (r *RAM) bytes(addr, length uint64) []byte {
	offset := addr - r.Base
	if length > uint64(len(r.Data)) || offset > uint64(len(r.Data))-length {
		return nil
	}
	return r.Data[offset : offset+length]
}

// Range 返回原始字节。并行运行时，只有持锁的 RAM 操作和 DMA 可以访问它。
func (r *RAM) Range(addr, length uint64) ([]byte, error) {
	data := r.bytes(addr, length)
	if data == nil {
		return nil, fmt.Errorf("RAM 越界，地址 0x%X，长度 %d 字节", addr, length)
	}
	return data, nil
}

func (r *RAM) IsRAM(addr uint64, size int) bool {
	if size != 1 && size != 2 && size != 4 && size != 8 {
		return false
	}
	return r.bytes(addr, uint64(size)) != nil
}

// ContainsPage 判断物理页是否完全位于 RAM，供 CPU 缓存页内访问范围。
func (r *RAM) ContainsPage(page uint64) bool {
	return r.bytes(page, PageSize) != nil
}

// Read 按小端序读取，低地址字节放在结果的低位。
func (r *RAM) Read(addr uint64, size int) (uint64, error) {
	if !r.IsRAM(addr, size) {
		return 0, fmt.Errorf("无效的 RAM 读取，地址 0x%X，长度 %d 字节", addr, size)
	}
	return r.ReadMapped(addr, size), nil
}

// Write 只写入 value 的低 size 个字节。
func (r *RAM) Write(addr uint64, size int, value uint64) error {
	if !r.IsRAM(addr, size) {
		return fmt.Errorf("无效的 RAM 写入，地址 0x%X，长度 %d 字节", addr, size)
	}
	r.WriteMapped(addr, size, value)
	return nil
}

// ReadMapped 读取已验证的 RAM 地址。调用方保证宽度合法且不越界。
func (r *RAM) ReadMapped(addr uint64, size int) uint64 {
	if v, ok := r.ReadDirect(addr, size); ok {
		return v
	}
	off := addr - r.Base
	return r.shared.read(off, r.Data[off:off+uint64(size)])
}

// ReadDirect 在独占 RAM 时读取已验证的地址。并行时由调用方改走带锁路径。
func (r *RAM) ReadDirect(addr uint64, size int) (uint64, bool) {
	if r.parallel {
		return 0, false
	}
	off := addr - r.Base
	return load(r.Data[off : off+uint64(size)]), true
}

// 已确认在 RAM 内的 64 位读写。多 hart 写入时仍需检查页版本和 LR 保留。
func (r *RAM) ReadMapped64(addr uint64) uint64 {
	if r.parallel {
		return r.ReadMapped(addr, 8)
	}
	return binary.LittleEndian.Uint64(r.Data[addr-r.Base:])
}

func (r *RAM) WriteMapped64(addr, value uint64) {
	if r.shared != nil || r.reserved.active != 0 {
		r.WriteMapped(addr, 8, value)
		return
	}
	binary.LittleEndian.PutUint64(r.Data[addr-r.Base:], value)
}

// WriteMapped 与 ReadMapped 的前提相同，写入仍需使代码副本和 LR 保留失效。
func (r *RAM) WriteMapped(addr uint64, size int, value uint64) {
	off := addr - r.Base
	data := r.Data[off : off+uint64(size)]
	if r.parallel {
		r.shared.write(off, data, value)
		return
	}
	store(data, value)
	// 单 hart 只需检查 LR 保留。只有写入跨页时才要遍历多个页版本。
	if r.shared == nil {
		if r.reserved.active != 0 {
			r.reserved.invalidate(off, uint64(size))
		}
	} else if off%PageSize+uint64(size) <= PageSize {
		r.shared.invalidate(off/PageSize, off, uint64(size))
	} else {
		r.MarkWritten(addr, uint64(size))
	}
}

func load(data []byte) uint64 {
	switch len(data) {
	case 8:
		return binary.LittleEndian.Uint64(data)
	case 4:
		return uint64(binary.LittleEndian.Uint32(data))
	case 2:
		return uint64(binary.LittleEndian.Uint16(data))
	default: // 调用方已检查宽度，这里只剩 1 字节
		return uint64(data[0])
	}
}

func store(data []byte, value uint64) {
	switch len(data) {
	case 8:
		binary.LittleEndian.PutUint64(data, value)
	case 4:
		binary.LittleEndian.PutUint32(data, uint32(value))
	case 2:
		binary.LittleEndian.PutUint16(data, uint16(value))
	default:
		data[0] = byte(value)
	}
}
