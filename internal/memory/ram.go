package memory

import (
	"encoding/binary"
	"fmt"
)

// RAM 表示一段连续的物理内存。容量为 len(Data) 字节。
// 例如 Base 为 0x80000000 时，物理地址 0x80000008 对应 Data[8]。
type RAM struct {
	Base      uint64
	Data      []byte
	writes    uint64 // 单 hart 无需加锁，只记录写入次数。
	shared    *sharedRAM
	exclusive bool
}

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

func (r *RAM) span(addr uint64, size int) []byte {
	if size != 1 && size != 2 && size != 4 && size != 8 {
		return nil
	}
	return r.bytes(addr, uint64(size))
}

func (r *RAM) IsRAM(addr uint64, size int) bool {
	return r.span(addr, size) != nil
}

// Read 按小端序读取，低地址字节放在结果的低位。
func (r *RAM) Read(addr uint64, size int) (uint64, error) {
	data := r.span(addr, size)
	if data == nil {
		return 0, fmt.Errorf("无效的 RAM 读取，地址 0x%X，长度 %d 字节", addr, size)
	}
	if r.shared != nil && !r.exclusive {
		return r.shared.read(addr-r.Base, data), nil
	}
	return load(data), nil
}

func load(data []byte) uint64 {
	switch len(data) {
	case 8:
		return binary.LittleEndian.Uint64(data)
	case 4:
		return uint64(binary.LittleEndian.Uint32(data))
	case 2:
		return uint64(binary.LittleEndian.Uint16(data))
	default: // span 已检查宽度，这里只剩 1 字节
		return uint64(data[0])
	}
}

// Write 只写入 value 的低 size 个字节。
func (r *RAM) Write(addr uint64, size int, value uint64) error {
	data := r.span(addr, size)
	if data == nil {
		return fmt.Errorf("无效的 RAM 写入，地址 0x%X，长度 %d 字节", addr, size)
	}
	if r.shared != nil && !r.exclusive {
		r.shared.write(addr-r.Base, data, value)
		return nil
	}
	store(data, value)
	if r.shared == nil {
		r.writes++
	} else {
		r.MarkWritten(addr, uint64(size))
	}
	return nil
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
