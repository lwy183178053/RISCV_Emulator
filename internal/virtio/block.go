// Package virtio 实现 VirtIO 1.x 的 MMIO 接口、块设备和有线网卡。
package virtio

import (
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
	Device
	Serial    string
	ReadOnly  bool
	SizeBytes uint64
	file      *os.File
	info      os.FileInfo
}

func NewBlock(f *os.File, readOnly bool) (*Block, error) {
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size()%sectorSize != 0 {
		f.Close()
		return nil, fmt.Errorf("%s 需要是 512 字节对齐的非空原始磁盘文件", f.Name())
	}
	b := &Block{file: f, info: info, SizeBytes: uint64(info.Size()), ReadOnly: readOnly}
	b.id = 2
	b.features = 1<<2 | 1<<9 // SEG_MAX、FLUSH
	if readOnly {
		b.features |= 1 << 5
	}
	le.PutUint64(b.config[:], b.SizeBytes/sectorSize)
	le.PutUint32(b.config[12:], maxQueue-2)
	b.handlers = []request{b.request}
	return b, nil
}

func (b *Block) SameFile(other *Block) bool { return os.SameFile(b.info, other.info) }
func (b *Block) Close() error               { return b.file.Close() }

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
	op := le.Uint32(header)
	sector := le.Uint64(header[8:])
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
		copy(id[:], b.Serial)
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
