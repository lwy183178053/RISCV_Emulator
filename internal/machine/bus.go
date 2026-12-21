package machine

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
	"github.com/lwy183178053/RISCV_Emulator/internal/virtio"
)

const (
	powerBase  = 0x100000
	clintSize  = 0x10000
	plicSize   = 0x200000 + 2*MaxHarts*0x1000
	uartSize   = 0x100
	MaxDisks   = 8
	MaxNICs    = 3
	virtioBase = 0x10001000
	virtioSize = 0x1000 // 每个 VirtIO 设备占一个 4 KiB 寄存器窗口
)

// 固定槽位，移除可选设备时其余设备的 MMIO 地址、PCI 编号和 IRQ 保持不变。
const (
	netSlot = MaxDisks + iota
	gpuSlot
	keyboardSlot
	pointerSlot
	soundSlot
	rngSlot
	consoleSlot
	extraNetSlot
	deviceCount = extraNetSlot + MaxNICs - 1
)

// 每个 hart 各有一个总线端口，记录本轮已执行步数。所有端口都连到同一块主板。
type Bus struct {
	*board
	steps uint64
}

type board struct {
	memory.RAM
	UART    UART
	CLINT   CLINT
	RTC     RTC
	PLIC    PLIC
	devices [deviceCount]*virtio.Device
	pci     bool
	Stopped bool
	Reboot  bool

	mu      sync.Mutex    // 只保护时钟和外设，普通访存不经过这把锁。
	changes atomic.Uint64 // 一次外设访问可改变多个 hart 的中断线。
	elapsed uint64        // 本轮已经计入 mtime 的步数
}

func (b *Bus) Memory() *memory.RAM { return &b.RAM }

// 同一轮各 hart 并行前进，时钟取最大进度。慢一些的 hart 读时间时也不会倒退。
func (b *board) advance(steps uint64) {
	if steps > b.elapsed {
		b.CLINT.MTime += steps - b.elapsed
		b.elapsed = steps
	}
}

func (b *Bus) Time() uint64 {
	b.mu.Lock()
	b.advance(b.steps)
	now := b.CLINT.MTime
	b.mu.Unlock()
	return now
}

func (b *Bus) attach(slot int, d *virtio.Device) {
	d.Base = virtioBase + uint64(slot)*virtioSize
	d.IRQ = uint32(slot + 1)
	if d.IRQ >= 10 { // IRQ 10、11 留给串口和 RTC。
		d.IRQ += 2
	}
	if b.pci {
		d.EnablePCI(pciBase + uint64(slot)*virtio.BARSize)
	}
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
	// 读寄存器也可能改变设备状态，例如读串口会取走一个字节。
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.Stopped {
		return 0, nil
	}
	b.advance(b.steps)
	b.changes.Add(1)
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
	if b.pci && (addr-pciECAM < pciECAMSize || addr-pciBase < pciSize) {
		return b.pciAccess(addr, size, v, write)
	}
	if slot := (addr - virtioBase) / virtioSize; !b.pci && slot < uint64(len(b.devices)) {
		if d := b.devices[slot]; d != nil {
			return d.Access(&b.RAM, addr-d.Base, size, uint32(v), write)
		}
	}
	return 0, fmt.Errorf("未映射地址或访问宽度错误 %#x (%d 字节)", addr, size)
}
