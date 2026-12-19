// Package machine 定义一台单核 RV64GC 虚拟计算机的硬件状态。
package machine

import (
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/cpu"
	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
	"github.com/lwy183178053/RISCV_Emulator/internal/virtio"
)

// Machine 把处理器、物理内存和外设组合成一台计算机。
type Machine struct {
	CPU cpu.CPU
	Bus

	// 可选设备，nil 表示没有接入。
	Keyboard *Keyboard
	Mouse    *Mouse
}

// New 创建单 hart 机器，各外设的基地址同时用于总线分发和生成设备树。
func New(ramSize int) *Machine {
	m := &Machine{
		CPU: cpu.CPU{Name: "MyRV64", HartID: 0},
		Bus: Bus{
			RAM:   memory.RAM{Base: 0x80000000, Data: make([]byte, ramSize)},
			CLINT: CLINT{Base: 0x02000000, MTimeCmp: ^uint64(0)},
			PLIC:  PLIC{Base: 0x0c000000},
			UART:  UART{Base: 0x10000000, IRQ: 10},
		},
	}
	m.CPU.Reset(m.RAM.Base)
	return m
}

func (m *Machine) AttachDisk(path string, readOnly bool) error {
	n := len(m.Disks)
	if n >= 8 {
		return fmt.Errorf("最多接入 8 块 VirtIO 磁盘")
	}
	disk, err := virtio.OpenBlock(path, readOnly)
	if err != nil {
		return err
	}
	disk.Base = 0x10001000 + uint64(n)*0x1000
	disk.IRQ = uint32(n + 1)
	m.Disks = append(m.Disks, disk)
	return nil
}

func (m *Machine) Step() (cpu.Trace, error) {
	if m.UART.interrupt() {
		m.PLIC.raise(m.UART.IRQ)
	}
	for _, disk := range m.Disks {
		if disk.Interrupt() {
			m.PLIC.raise(disk.IRQ)
		}
	}
	m.CPU.SetSignals(m.CLINT.MTime, m.CLINT.MSIP, m.CLINT.MTime >= m.CLINT.MTimeCmp,
		m.PLIC.notify(&m.PLIC.M), m.PLIC.notify(&m.PLIC.S))
	trace, err := m.CPU.Step(&m.Bus)
	if err == nil {
		m.CLINT.MTime++
		// 单 hart 空闲时直接走到下一次定时中断，每次最多跳过 10 ms。
		if trace.Name == "WFI" && m.CLINT.MTimeCmp > m.CLINT.MTime {
			m.CLINT.MTime += min(m.CLINT.MTimeCmp-m.CLINT.MTime, Timebase/100)
		}
	}
	return trace, err
}
