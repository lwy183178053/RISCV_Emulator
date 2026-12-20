package virtio

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

func TestBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(path, make([]byte, 2*sectorSize), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	disk, err := NewBlock(f, false)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()

	// 分两段写入最后一个扇区，越界或回绕的扇区号必须被拒绝。
	want := bytes.Repeat([]byte{1, 2, 3, 4}, sectorSize/4)
	parts := []buffer{{data: want[:128]}, {data: want[128:]}}
	if disk.transfer(blkOut, 1, parts) != ok {
		t.Fatal("分段写入失败")
	}
	for _, sector := range []uint64{2, 1 << 55, ^uint64(0)} {
		if disk.transfer(blkOut, sector, parts) != ioError {
			t.Fatalf("允许写入越界扇区 %d", sector)
		}
	}
	f, err = os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ro, err := NewBlock(f, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	status := ro.transfer(blkOut, 0, parts)
	if status != ioError || ro.features&(1<<5) == 0 || ro.SizeBytes != 2*sectorSize {
		t.Fatal("只读属性或写保护错误")
	}

	// 通过只读设备的队列读回。三个描述符依次指向请求头、数据和状态字节。
	ram := memory.New(0, 2*memory.PageSize, true)
	const payload = memory.PageSize
	q := queue{size: 4, ready: true, avail: 64, used: 80}
	ro.regs.queues[0] = q
	ro.regs.status = 4
	table := []struct {
		addr        uint64
		size        uint32
		flags, next uint16
	}{{128, 16, 1, 1}, {payload, sectorSize, 3, 2}, {144, 1, 2, 0}}
	if _, err := binary.Encode(ram.Data, le, table); err != nil {
		t.Fatal(err)
	}
	ram.Data[q.avail+2] = 1 // avail.idx
	ram.Data[128] = blkIn
	ram.Data[136] = 1 // 请求扇区号
	ram.Data[144] = 255
	code, _ := ram.Code(payload, new(memory.CodeCache))
	ram.LoadReserved(0, payload, 4)
	if _, err := ro.Access(&ram, 0x50, 4, 0, true); err != nil {
		t.Fatal(err)
	}
	if !code.Changed(&ram) || ram.StoreConditional(0, payload, 4, 0) {
		t.Fatal("DMA 写入后必须重新取指并使 LR 保留失效")
	}
	if le.Uint32(ram.Data[q.used+8:]) != sectorSize+1 {
		t.Fatal("已用长度应包含一个扇区和状态字节")
	}
	if ram.Data[144] != ok || ram.Data[q.used+2] != 1 || !ro.Interrupt() || !bytes.Equal(ram.Data[payload:payload+sectorSize], want) {
		t.Fatal("磁盘数据、完成状态或中断错误")
	}
}

func TestInvalidDescriptor(t *testing.T) {
	ram := &memory.RAM{Data: make([]byte, 16)}
	q := queue{size: 1}
	ram.Data[12] = 1 // 下一项仍指向自己
	if _, err := q.chain(ram, new(memory.DMA), 0); err == nil {
		t.Fatal("应拒绝循环链")
	}
	ram.Data[12] = 0
	le.PutUint64(ram.Data, ^uint64(0))
	le.PutUint32(ram.Data[8:], 8)
	if _, err := q.chain(ram, new(memory.DMA), 0); err == nil {
		t.Fatal("应拒绝地址回绕")
	}
}
