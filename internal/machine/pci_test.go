package machine

import (
	"bytes"
	"testing"
)

// 从 ECAM 枚举到读取熵源，全程通过客机能看到的寄存器操作，覆盖 DMA 与中断屏蔽。
func TestVirtioPCI(t *testing.T) {
	m := testMachine(t, 16384, 2)
	m.AttachRNG()
	const cfg = pciECAM + (rngSlot+1)<<15
	const bar = pciBase + 0x20000
	read := func(addr uint64, size int) uint64 {
		t.Helper()
		v, err := m.Read(addr, size)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	write := func(addr uint64, size int, value uint64) {
		t.Helper()
		if err := m.Write(addr, size, value); err != nil {
			t.Fatal(err)
		}
	}
	mmio := uint64(virtioBase + rngSlot*virtioSize)
	if read(mmio+8, 4) != 4 {
		t.Fatal("默认应能从 MMIO 枚举 RNG")
	}
	m.EnablePCI()
	m.AttachNet(0, [6]byte{2, 0, 0, 0, 0, 1}, false)
	tree := m.DeviceTree()
	if !bytes.Contains(tree, []byte("pci-host-ecam-generic")) || bytes.Contains(tree, []byte("virtio,mmio")) {
		t.Fatal("PCI 设备不能在设备树中重复出现")
	}
	if _, err := m.Read(mmio, 4); err == nil || read(pciECAM, 4) != 0xffffffff || read(cfg+4096, 2) != 0xffff || read(cfg, 4) != 0x10441af4 {
		t.Fatal("PCI 总线、槽位或功能号错误")
	}
	write(cfg+0x10, 4, 0xffffffff)
	if read(cfg+0x10, 4) != 0xfffff000 {
		t.Fatal("BAR0 不是 4 KiB")
	}
	write(cfg+0x10, 4, bar)
	if read(bar, 4) != 0xffffffff {
		t.Fatal("Memory Space 禁用时 BAR 不应响应")
	}
	write(cfg+4, 2, 2)
	var caps [6]uint64
	for p, count := read(cfg+0x34, 1), 0; p != 0; p, count = read(cfg+p+1, 1), count+1 {
		if count >= 5 || read(cfg+p, 1) != 9 {
			t.Fatal("PCI capability 链错误")
		}
		caps[read(cfg+p+3, 1)] = cfg + p
	}
	common := bar + read(caps[1]+8, 4)
	notify := bar + read(caps[2]+8, 4)
	isr := bar + read(caps[3]+8, 4)
	write(common, 4, 1)
	write(caps[5]+8, 4, 4)
	write(caps[5]+12, 4, 4)
	if read(common+4, 4) != 1 || read(caps[5]+16, 4) != 1 || read(common+18, 2) != 1 {
		t.Fatal("设备特性、间接访问或队列数量错误")
	}
	write(common+8, 4, 1)
	write(common+12, 4, 1)
	write(common+20, 1, 15)
	write(common+22, 2, 1)
	if read(common+24, 2) != 0 {
		t.Fatal("不存在的队列必须返回 0")
	}
	write(common+22, 2, 0)
	write(common+24, 2, 2)
	base := m.RAM.Base
	write(common+32, 4, base)
	write(common+36, 4, base>>32)
	write(common+40, 8, base+32)
	write(common+48, 8, base+48)
	write(base, 8, base+256)
	write(base+8, 4, 8192)
	write(base+12, 2, 2)
	write(base+34, 2, 1)
	write(common+28, 2, 1)
	write(notify, 2, 0)
	if read(base+50, 2) != 0 {
		t.Fatal("未开启 Bus Master 就执行了 DMA")
	}
	write(cfg+4, 2, 0x406) // 允许 DMA，但屏蔽 INTx
	write(notify, 2, 0)
	m.signals(0)
	if read(base+50, 2) != 1 || read(base+56, 4) != 4096 || bytes.Equal(m.RAM.Data[256:320], make([]byte, 64)) ||
		read(cfg+6, 2)&8 == 0 || m.PLIC.Pending != 0 {
		t.Fatal("RNG 请求完成或中断屏蔽错误")
	}
	write(cfg+4, 2, 6)
	m.signals(0)
	if m.PLIC.Pending != 1<<16 || read(isr, 1) != 1 || read(isr, 1) != 0 || read(cfg+6, 2)&8 != 0 {
		t.Fatal("INTA 路由或 ISR 读清零错误")
	}
	write(common+20, 1, 0)
	if read(common+28, 2) != 0 || read(common+20, 1) != 0 {
		t.Fatal("设备复位失败")
	}
}
