package virtio

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

func testDisk(t *testing.T, ro bool) *Block {
	t.Helper()
	path := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(path, make([]byte, 2*sectorSize), 0600); err != nil {
		t.Fatal(err)
	}
	b, err := OpenBlock(path, ro)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

func TestQueue(t *testing.T) {
	b := testDisk(t, false)
	ram := &memory.RAM{Base: 0x80000000, Data: make([]byte, 4096)}
	write := func(offset uint64, v uint32) {
		t.Helper()
		if _, err := b.Access(ram, offset, 4, v, true); err != nil {
			t.Fatal(err)
		}
	}
	read := func(offset, want uint64) {
		t.Helper()
		if got, err := b.Access(ram, offset, 4, 0, false); err != nil || got != want {
			t.Fatalf("寄存器 %#x=%#x，期望 %#x, %v", offset, got, want, err)
		}
	}
	read(0, 0x74726976)
	read(4, 2)
	read(8, 2)
	read(0x100, 2)
	write(0x70, 3)
	write(0x14, 1)
	read(0x10, 1)
	write(0x24, 1)
	write(0x20, 1)
	write(0x70, 11)
	read(0x70, 11)
	write(0x38, 4)
	write(0x80, 0x80000000)
	write(0x90, 0x80000100)
	write(0xa0, 0x80000200)
	write(0x44, 1)
	write(0x70, 15)
	desc := func(id, addr, size, flags int) {
		d := ram.Data[id*16:]
		le.PutUint64(d, ram.Base+uint64(addr))
		le.PutUint32(d[8:], uint32(size))
		le.PutUint16(d[12:], uint16(flags))
		le.PutUint16(d[14:], uint16(id+1))
	}
	// 头 + 两段数据 + 状态，在扇区 1 写入 512 字节再读回。
	desc(0, 0x300, 16, 1)
	desc(1, 0x400, 128, 1)
	desc(2, 0x500, 384, 1)
	desc(3, 0x800, 1, 2)
	le.PutUint32(ram.Data[0x300:], blkOut)
	le.PutUint64(ram.Data[0x308:], 1)
	ram.Data[0x400], ram.Data[0x67f] = 0x12, 0x34
	for n := 1; n <= 2; n++ {
		ram.Data[0x800] = 255
		le.PutUint16(ram.Data[0x102:], uint16(n))
		write(0x50, 0)
		if ram.Data[0x800] != ok || le.Uint16(ram.Data[0x202:]) != uint16(n) {
			t.Fatal("状态或 used.idx 未更新")
		}
		read(0x60, 1)
		write(0x64, 1)
		read(0x60, 0)
		if n == 1 {
			desc(1, 0x400, 128, 3)
			desc(2, 0x500, 384, 3)
			le.PutUint32(ram.Data[0x300:], blkIn)
			ram.Data[0x400], ram.Data[0x67f] = 0, 0
		}
	}
	if ram.Data[0x400] != 0x12 || ram.Data[0x67f] != 0x34 || le.Uint32(ram.Data[0x210:]) != 513 {
		t.Fatal("分段缓冲未完成读写，或完成长度有误")
	}
	write(0x70, 0)
	read(0x44, 0)
	read(0x70, 0)
}

func TestBlockBounds(t *testing.T) {
	for _, ro := range []bool{false, true} {
		b := testDisk(t, ro)
		data := []buffer{{bytes.Repeat([]byte{1}, sectorSize), false}}
		if ro {
			if b.features()&(1<<5) == 0 {
				t.Fatal("未公布只读属性")
			}
			if _, status := b.transfer(blkOut, 0, data); status != ioError {
				t.Fatal("允许写入只读盘")
			}
		}
		for _, sector := range []uint64{2, 1 << 55, ^uint64(0)} {
			if _, status := b.transfer(blkOut, sector, data); status != ioError {
				t.Fatal("允许越界写入")
			}
		}
		raw, err := os.ReadFile(b.file.Name())
		if err != nil || !bytes.Equal(raw, make([]byte, 1024)) {
			t.Fatal("磁盘被意外更改")
		}
	}
}

func TestInvalidDescriptor(t *testing.T) {
	ram := &memory.RAM{Data: make([]byte, 128)}
	q := queue{size: 1}
	ram.Data[12] = 1
	if _, err := q.chain(ram, ram.Data, 0); err == nil {
		t.Fatal("应拒绝循环链")
	}
	ram.Data[12] = 0
	le.PutUint64(ram.Data, ^uint64(0))
	le.PutUint32(ram.Data[8:], 8)
	if _, err := q.chain(ram, ram.Data, 0); err == nil {
		t.Fatal("应拒绝地址回绕")
	}
}
