package memory

import (
	"encoding/binary"
	"fmt"
)

// RAM 表示一段连续的物理内存。容量为 len(Data) 字节。
// 例如 Base 为 0x80000000 时，物理地址 0x80000008 对应 Data[8]。
type RAM struct {
	Base   uint64
	Data   []byte
	Writes uint64 // 每次写入推进版本，供各 hart 的 LR/SC 检查
}

// Range 提供给 DMA 和普通访存共用的边界检查，先做减法避免地址加长度溢出。
func (r *RAM) Range(addr, length uint64) ([]byte, error) {
	offset := addr - r.Base
	if length > uint64(len(r.Data)) || offset > uint64(len(r.Data))-length {
		return nil, fmt.Errorf("RAM 越界，地址 0x%X，长度 %d 字节", addr, length)
	}
	return r.Data[offset : offset+length], nil
}

// span 先检查整段地址，避免越界写入只修改了一部分字节。
func (r *RAM) span(addr uint64, size int) ([]byte, error) {
	if size != 1 && size != 2 && size != 4 && size != 8 {
		return nil, fmt.Errorf("不支持 %d 字节访存", size)
	}
	return r.Range(addr, uint64(size))
}

func (r *RAM) IsRAM(addr uint64, size int) bool {
	_, err := r.span(addr, size)
	return err == nil
}

func (r *RAM) WriteVersion() uint64 { return r.Writes }

// Read 按小端序读取，低地址字节放在结果的低位。
func (r *RAM) Read(addr uint64, size int) (uint64, error) {
	data, err := r.span(addr, size)
	if err != nil {
		return 0, err
	}
	switch size {
	case 8:
		return binary.LittleEndian.Uint64(data), nil
	case 4:
		return uint64(binary.LittleEndian.Uint32(data)), nil
	case 2:
		return uint64(binary.LittleEndian.Uint16(data)), nil
	default: // span 已检查宽度，这里只剩 1 字节
		return uint64(data[0]), nil
	}
}

// Write 只写入 value 的低 size 个字节。
func (r *RAM) Write(addr uint64, size int, value uint64) error {
	data, err := r.span(addr, size)
	if err != nil {
		return err
	}
	r.Writes++
	switch size {
	case 8:
		binary.LittleEndian.PutUint64(data, value)
	case 4:
		binary.LittleEndian.PutUint32(data, uint32(value))
	case 2:
		binary.LittleEndian.PutUint16(data, uint16(value))
	default:
		data[0] = byte(value)
	}
	return nil
}
