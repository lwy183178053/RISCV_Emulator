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
}

// New 创建单 hart 机器，各外设的基地址同时用于总线分发和生成设备树。
func New(ramSize int) *Machine {
	m := &Machine{
		CPU: cpu.CPU{Name: "MyRV64"},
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
	disk.Base = 0x10001000 + uint64(n)*virtioSize
	disk.IRQ = uint32(n + 1)
	m.Disks = append(m.Disks, disk)
	return nil
}

// 先汇总外设中断，CPU 在执行下一条指令前决定是否进入中断处理程序。
func (m *Machine) Step() (idleTicks uint64, err error) {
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
	idle, err := m.CPU.Step(&m.Bus)
	if err != nil {
		return 0, err
	}
	m.CLINT.MTime++
	// WFI 期间跳至下一次定时中断。最多跳过 10 ms，保证串口及时响应。
	if idle && m.CLINT.MTimeCmp > m.CLINT.MTime {
		idleTicks = min(m.CLINT.MTimeCmp-m.CLINT.MTime, Timebase/100)
		m.CLINT.MTime += idleTicks
	}
	return idleTicks, nil
}
