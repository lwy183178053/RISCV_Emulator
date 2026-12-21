package virtio

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

type descriptor struct {
	addr        uint64
	size        uint32
	flags, next uint16
}

// 描述符表后依次放置可用环和已用环。两类设备都从第 0 项开始处理一条链。
func testQueue(t *testing.T, ram *memory.RAM, base uint64, size uint32, chain ...descriptor) queue {
	t.Helper()
	avail := base + 16*uint64(size)
	if _, err := binary.Encode(ram.Data[base:avail], le, chain); err != nil {
		t.Fatal(err)
	}
	ram.Data[avail+2] = 1 // avail.idx
	return queue{size: size, ready: true, desc: base, avail: avail, used: avail + 16}
}

func TestConsolePorts(t *testing.T) {
	ram := memory.New(0, 4096, true)
	d := NewConsole(2, false)
	d.EnablePCI(0x40000000)
	if le.Uint16(d.pci[10:]) != 0x0780 || len(d.regs.queues) != 6 {
		t.Fatal("Linux 需要可识别的 PCI 通信控制器和每个端口的独立队列")
	}
	d.pci[4] |= 4
	d.regs.status = driverOK
	d.regs.queues[3] = testQueue(t, &ram, 0, 1, descriptor{256, 8, 0, 0})
	le.PutUint16(ram.Data[262:], 1) // DEVICE_READY
	if err := d.notify(&ram, 3); err != nil {
		t.Fatal(err)
	}
	// 驱动延迟提供控制接收区时，事件仍须保留，按端口顺序送达。
	for port := range 2 {
		d.regs.queues[2] = testQueue(t, &ram, 64, 1, descriptor{512, 8, 2, 0})
		if err := d.notify(&ram, 2); err != nil || le.Uint64(ram.Data[512:]) != 1<<48|1<<32|uint64(port) {
			t.Fatal("控制队列丢失端口", port, err)
		}
	}
}

func TestAndroidSensors(t *testing.T) {
	ram := memory.New(0, 8192, true)
	d := NewConsole(20, true)
	d.regs.status = driverOK
	// 通过 hvc18 的发送队列注入真实控制包，分别从 hvc18、hvc19 读出应答。
	packet := func(text string) []byte {
		return append(le.AppendUint32(make([]byte, 4), uint32(len(text))), text...)
	}
	send := func(raw []byte) {
		t.Helper()
		copy(ram.Data[1024:], raw)
		d.regs.queues[39] = testQueue(t, &ram, 0, 1, descriptor{1024, uint32(len(raw)), 0, 0})
		if err := d.notify(&ram, 39); err != nil {
			t.Fatal(err)
		}
	}
	receive := func(index, size uint32, want string) {
		t.Helper()
		q := testQueue(t, &ram, 128+uint64(index-38)*64, 1, descriptor{768, size, 2, 0})
		d.regs.queues[index] = q
		d.regs.interrupt = 0
		if err := d.notify(&ram, index); err != nil {
			t.Fatal(err)
		}
		if d.Interrupt() != (want != "") || (d.regs.queues[index].next == 1) != (want != "") {
			t.Fatalf("队列 %d 的中断或已用环错误", index)
		}
		if want != "" {
			n := le.Uint32(ram.Data[q.used+8:])
			if n != uint32(len(want)) || string(ram.Data[768:768+n]) != want {
				t.Fatalf("队列 %d 响应长度或内容错误", index)
			}
		}
	}
	list := packet("list-sensors")
	send(list[:5])
	send(list[5:10])
	send(list[10:])
	receive(38, 3, "\x02\x00\x00")
	receive(38, 64, "\x80\x02\x00\x00\x001\n")
	cmds := append(packet("time:1234"), packet("set-delay:20")...)
	send(append(cmds, packet("set:acceleration:1")...))
	receive(40, 64, "\x02\x00\x00\x80\x19\x00\x00\x00acceleration:0:9.80665:0\n")
	send(packet("set:acceleration:0"))
	receive(40, 64, "")
	send([]byte{0, 0, 0, 0, 255, 255, 255, 255})
	send(list)
	d.setStatus(0)
	d.regs.status = driverOK
	receive(38, 64, "")
	// 客机先挂好接收缓冲时，发送请求应直接完成已挂起的读取。
	send(list)
	if d.regs.queues[38].next != 1 || string(ram.Data[776:778]) != "1\n" {
		t.Fatal("设备重置后未投递传感器列表")
	}
	d = NewConsole(20, false)
	d.regs.status = driverOK
	send(list)
	receive(38, 64, "")
}

func TestBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(path, make([]byte, 2*sectorSize), 0600); err != nil {
		t.Fatal(err)
	}
	openDisk := func(mode int) *Block {
		t.Helper()
		f, err := os.OpenFile(path, mode, 0)
		if err != nil {
			t.Fatal(err)
		}
		disk, err := NewBlock(f, mode == os.O_RDONLY)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { disk.Close() })
		return disk
	}

	// 分两段写入最后一个扇区，越界或回绕的扇区号必须被拒绝。
	disk := openDisk(os.O_RDWR)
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
	ro := openDisk(os.O_RDONLY)
	status := ro.transfer(blkOut, 0, parts)
	if status != ioError || ro.features&(1<<5) == 0 || ro.SizeBytes != 2*sectorSize {
		t.Fatal("只读属性或写保护错误")
	}

	// 通过只读设备的队列读回。三个描述符依次指向请求头、数据和状态字节。
	ram := memory.New(0, 2*memory.PageSize, true)
	const payload = memory.PageSize
	q := testQueue(t, &ram, 0, 4,
		descriptor{128, 16, 1, 1},
		descriptor{payload, sectorSize, 3, 2},
		descriptor{144, 1, 2, 0},
	)
	ro.regs.queues[0] = q
	ro.regs.status = driverOK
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

func TestNet(t *testing.T) {
	n := NewNet([6]byte{2, 1, 2, 3, 4, 5})
	ram := &memory.RAM{Data: make([]byte, 1024)}
	tx := make(chan []byte, 1)
	n.regs.driver[0], n.regs.status = n.features, driverOK
	n.SetLink(tx)
	if n.config[6] != 1 || n.regs.interrupt != irqConfig {
		t.Fatal("插网线后应报告链路已连接")
	}
	// 每条队列提供一个描述符。接收队列允许设备写，发送队列只允许读。
	frame := bytes.Repeat([]byte{0x33}, 64)
	const stride, payload = 256, 64
	length := uint32(netHeader + len(frame))
	n.regs.queues[0] = testQueue(t, ram, 0, 1, descriptor{payload, length, 2, 0})
	n.regs.queues[1] = testQueue(t, ram, stride, 1, descriptor{stride + payload, length, 0, 0})
	rx := &n.regs.queues[0]
	copy(ram.Data[stride+payload+netHeader:], frame)
	for i := range 2 {
		if _, err := n.Access(ram, 0x50, 4, uint32(i), true); err != nil {
			t.Fatal(err)
		}
	}
	if len(tx) != 1 || !bytes.Equal(<-tx, frame) || rx.next != 0 {
		t.Fatal("发送应去掉 VirtIO 包头，且不能提前消耗接收缓冲")
	}
	// 接收描述符比实际帧大，尾部未写入的 64 字节仍可 SC。
	le.PutUint32(ram.Data[rx.desc+8:], 192)
	ram.LoadReserved(0, payload+128, 4)
	if err := n.Receive(ram, frame); err != nil {
		t.Fatal(err)
	}
	if !ram.StoreConditional(0, payload+128, 4, 1) || le.Uint32(ram.Data[rx.used+8:]) != length {
		t.Fatal("网卡只能报告并使实际写入的范围失效")
	}
	packet := ram.Data[payload : payload+netHeader+len(frame)]
	if le.Uint16(packet[10:]) != 1 || !bytes.Equal(packet[netHeader:], frame) ||
		le.Uint16(ram.Data[rx.used+2:]) != 1 || n.regs.interrupt != irqUsed|irqConfig {
		t.Fatal("接收包头、帧内容、完成队列或中断有误")
	}
	n.SetLink(nil)
	if n.config[6] != 0 || n.generation != 2 {
		t.Fatal("断开后状态未更新")
	}
}
