// Package machine 定义一台 RV64GC 虚拟计算机的硬件状态。
package machine

import (
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/lwy183178053/RISCV_Emulator/internal/cpu"
	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
	"github.com/lwy183178053/RISCV_Emulator/internal/virtio"
)

// 每个硬件线程有独立的寄存器、特权状态和地址转换缓存。
type Hart struct {
	// 每步都会写 port.steps，靠近本 hart 的 PC，避免与下一个 hart 争用缓存行。
	port Bus
	cpu.CPU
	waiting bool
	work    chan int
	err     error
}

const (
	DefaultModel = "MyRV64"
	MaxHarts     = 32 // 64 个 hart 时，这套 OpenSBI 的保护区会覆盖 U-Boot 的初始栈。
)

type Machine struct {
	Model          string
	Harts          []Hart
	ThreadsPerCore int
	HardwareAD     bool
	Disks          []*virtio.Block
	Net            *virtio.Net
	Bus
	round   sync.WaitGroup
	workers sync.WaitGroup
}

// 同一核心内的 hart 连续编号。所有 hart 共享内存、外设和时钟。
func New(ramSize, cores, threadsPerCore int) *Machine {
	count := cores * threadsPerCore
	m := &Machine{
		Model:          DefaultModel,
		Harts:          make([]Hart, count),
		ThreadsPerCore: threadsPerCore,
		Bus: Bus{board: &board{
			RAM:   memory.New(0x80000000, ramSize, count > 1),
			CLINT: CLINT{Base: 0x02000000, MTimeCmp: make([]uint64, count), MSIP: make([]bool, count)},
			PLIC:  PLIC{Base: 0x0c000000, Contexts: make([]PLICContext, 2*count)},
			RTC:   RTC{base: uint64(time.Now().UnixNano())},
			UART:  UART{Base: 0x10000000, IRQ: 10},
		}},
	}
	for id := range m.Harts {
		h := &m.Harts[id]
		h.HartID = uint64(id)
		h.port = m.Bus
		h.Reset(m.RAM.Base, &h.port)
		m.CLINT.MTimeCmp[id] = ^uint64(0)
	}
	return m
}

// AttachDisk 接管已打开的文件，失败时也会关闭它。
func (m *Machine) AttachDisk(file *os.File, readOnly bool) error {
	n := len(m.Disks)
	if n >= MaxDisks {
		file.Close()
		return fmt.Errorf("最多接入 %d 块 VirtIO 磁盘", MaxDisks)
	}
	disk, err := virtio.NewBlock(file, readOnly)
	if err != nil {
		return err
	}
	for _, other := range m.Disks {
		if disk.SameFile(other) {
			disk.Close()
			return fmt.Errorf("重复接入同一个磁盘文件 %s", file.Name())
		}
	}
	m.attach(n, &disk.Device)
	disk.Serial = fmt.Sprintf("%s-disk%d", DefaultModel, n)
	m.Disks = append(m.Disks, disk)
	return nil
}

func (m *Machine) CloseDisks() {
	for i, disk := range m.Disks {
		disk.Close()
		m.devices[i] = nil
	}
	m.Disks = nil
}

func (m *Machine) AttachNet(mac [6]byte) {
	m.Net = virtio.NewNet(mac)
	m.attach(MaxDisks, &m.Net.Device)
}

// 先汇总外设中断，CPU 在执行下一条指令前决定是否进入中断处理程序。
func (m *Machine) signals(id int) {
	if m.UART.interrupt() {
		m.PLIC.raise(m.UART.IRQ)
	}
	if m.RTC.interrupt(m.CLINT.MTime) {
		m.PLIC.raise(rtcIRQ)
	}
	for _, d := range m.devices {
		if d != nil && d.Interrupt() {
			m.PLIC.raise(d.IRQ)
		}
	}
	var externalM, externalS bool
	if m.PLIC.Pending != 0 {
		externalM = m.PLIC.notify(&m.PLIC.Contexts[2*id])
		externalS = m.PLIC.notify(&m.PLIC.Contexts[2*id+1])
	}
	m.Harts[id].SetSignals(m.CLINT.MSIP[id], m.CLINT.MTime >= m.CLINT.MTimeCmp[id], externalM, externalS)
}
