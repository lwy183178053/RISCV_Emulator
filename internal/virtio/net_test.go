package virtio

import (
	"bytes"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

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
	for i := range 2 {
		base := uint64(i * stride)
		q := queue{size: 1, ready: true, desc: base, avail: base + 16, used: base + 32}
		n.regs.queues[i] = q
		le.PutUint64(ram.Data[base:], base+payload)
		le.PutUint32(ram.Data[base+8:], netHeader+uint32(len(frame)))
		ram.Data[q.avail+2] = 1
	}
	rx := &n.regs.queues[0]
	ram.Data[rx.desc+12] = 2 // VIRTQ_DESC_F_WRITE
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
	if !ram.StoreConditional(0, payload+128, 4, 1) || le.Uint32(ram.Data[rx.used+8:]) != netHeader+uint32(len(frame)) {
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
