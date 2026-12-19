// Package virtio 实现 VirtIO 1.x 的 MMIO 接口和单队列块设备。
package virtio

import (
	"encoding/binary"
	"fmt"
	"os"
)

const (
	sectorSize = 512
	blkIn      = 0
	blkOut     = 1
	blkFlush   = 4
	blkID      = 8

	ok          = 0
	ioError     = 1
	unsupported = 2
)

type Block struct {
	Base      uint64
	IRQ       uint32
	ReadOnly  bool
	SizeBytes uint64
	file      *os.File
	regs      registers
}

func OpenBlock(path string, readOnly bool) (*Block, error) {
	mode := os.O_RDONLY
	if !readOnly {
		mode = os.O_RDWR
	}
	f, err := os.OpenFile(path, mode, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size()%sectorSize != 0 {
		f.Close()
		return nil, fmt.Errorf("%s 需要是 512 字节对齐的非空原始磁盘文件", path)
	}
	return &Block{file: f, SizeBytes: uint64(info.Size()), ReadOnly: readOnly}, nil
}

func (b *Block) Close() error    { return b.file.Close() }
func (b *Block) Interrupt() bool { return b.regs.interrupt != 0 }

// 一次请求依次包含头、零个或多个数据缓冲和末尾的状态字节。
func (b *Block) request(chain []buffer) (uint32, error) {
	if len(chain) < 2 || chain[0].write || len(chain[0].data) < 16 {
		return 0, fmt.Errorf("无效的 VirtIO 块请求头")
	}
	last := chain[len(chain)-1]
	if !last.write || len(last.data) < 1 {
		return 0, fmt.Errorf("缺少可写的 VirtIO 状态字节")
	}
	header := chain[0].data
	op := binary.LittleEndian.Uint32(header)
	sector := binary.LittleEndian.Uint64(header[8:])
	n, status := b.transfer(op, sector, chain[1:len(chain)-1])
	last.data[0] = status
	return n + 1, nil
}

func (b *Block) transfer(op uint32, sector uint64, data []buffer) (uint32, byte) {
	switch op {
	case blkFlush:
		if !b.ReadOnly && b.file.Sync() != nil {
			return 0, ioError
		}
		return 0, ok
	case blkID:
		if len(data) != 1 || !data[0].write || len(data[0].data) < 20 {
			return 0, ioError
		}
		var id [20]byte
		copy(id[:], "MyRV64-disk")
		copy(data[0].data, id[:])
		return 20, ok
	case blkOut:
		if b.ReadOnly {
			return 0, ioError
		}
	case blkIn:
	default:
		return 0, unsupported
	}

	// 整条链先检查再操作，避免越界写扩大镜像。
	var total uint64
	for _, buf := range data {
		if buf.write != (op == blkIn) {
			return 0, ioError
		}
		total += uint64(len(buf.data))
	}
	if total%sectorSize != 0 || total > b.SizeBytes || sector > (b.SizeBytes-total)/sectorSize || total >= 1<<32 {
		return 0, ioError
	}
	offset := int64(sector * sectorSize)
	var written uint32
	for _, buf := range data {
		if op == blkIn {
			n, err := b.file.ReadAt(buf.data, offset)
			written += uint32(n)
			if err != nil {
				return written, ioError
			}
		} else if _, err := b.file.WriteAt(buf.data, offset); err != nil {
			return 0, ioError
		}
		offset += int64(len(buf.data))
	}
	return written, ok
}
