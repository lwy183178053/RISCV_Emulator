package machine

import (
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
	"github.com/lwy183178053/RISCV_Emulator/internal/virtio"
)

const (
	powerBase  = 0x100000
	clintSize  = 0x10000
	plicSize   = 0x200000 + 2*MaxHarts*0x1000
	uartSize   = 0x100
	maxDisks   = 8
	virtioBase = 0x10001000
	virtioSize = 0x1000 // 每个 VirtIO 设备占一个 4 KiB 寄存器窗口
)

// Bus 按物理地址选设备。RAM 之外的读写可能有副作用，例如读串口会取走一个字节。
type Bus struct {
	memory.RAM
	UART      UART
	CLINT     CLINT
	RTC       RTC
	PLIC      PLIC
	devices   [maxDisks + 1]*virtio.Device // 前八个槽位接磁盘，最后一个接网卡
	ioChanged bool                         // MMIO 读写都可能改变设备中断线
	Stopped   bool
	Reboot    bool
}

func (b *Bus) attach(slot int, d *virtio.Device) {
	d.Base = virtioBase + uint64(slot)*virtioSize
	d.IRQ = uint32(slot + 1)
	b.devices[slot] = d
}

func (b *Bus) Read(addr uint64, size int) (uint64, error) {
	if addr >= b.RAM.Base {
		return b.RAM.Read(addr, size)
	}
	return b.mmio(addr, size, 0, false)
}

func (b *Bus) Write(addr uint64, size int, v uint64) error {
	if addr >= b.RAM.Base {
		return b.RAM.Write(addr, size, v)
	}
	_, err := b.mmio(addr, size, v, true)
	return err
}

// 设备只看寄存器相对于各自基地址的偏移。无符号数相减时低于基址会回绕为大数。
func (b *Bus) mmio(addr uint64, size int, v uint64, write bool) (uint64, error) {
	b.ioChanged = true
	switch {
	case addr-b.UART.Base < uartSize && size == 1:
		return b.UART.access(addr-b.UART.Base, byte(v), write)
	case addr-b.CLINT.Base < clintSize:
		return b.CLINT.access(addr-b.CLINT.Base, size, v, write)
	case addr-rtcBase < 32 && size == 4 && addr%4 == 0:
		return b.RTC.access(b.CLINT.MTime, addr-rtcBase, uint32(v), write), nil
	case addr-b.PLIC.Base < plicSize && size == 4 && addr%4 == 0:
		return b.PLIC.access(addr-b.PLIC.Base, uint32(v), write)
	case addr == powerBase && (size == 2 || size == 4):
		if write && (uint16(v) == 0x5555 || uint16(v) == 0x7777) {
			b.Stopped = true
			b.Reboot = uint16(v) == 0x7777
		}
		return 0, nil
	}
	if slot := (addr - virtioBase) / virtioSize; slot < uint64(len(b.devices)) {
		if d := b.devices[slot]; d != nil {
			return d.Access(&b.RAM, addr-d.Base, size, uint32(v), write)
		}
	}
	return 0, fmt.Errorf("未映射地址或访问宽度错误 %#x (%d 字节)", addr, size)
}
