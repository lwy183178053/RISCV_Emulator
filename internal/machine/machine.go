// Package machine 定义一台 RV64GC 虚拟计算机的硬件状态。
package machine

import (
	"fmt"
	"os"
	"time"

	"github.com/lwy183178053/RISCV_Emulator/internal/cpu"
	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
	"github.com/lwy183178053/RISCV_Emulator/internal/virtio"
)

// 每个硬件线程有独立的寄存器、特权状态和地址转换缓存。
type Hart struct {
	cpu.CPU
	waiting bool
}

// 当前 OpenSBI 在 64 个 hart 时会把 U-Boot 的初始栈划进 M 模式保护区。
// 此处采用本套固件已验证的上限。
const MaxHarts = 32

type Machine struct {
	Model          string
	Harts          []Hart
	ThreadsPerCore int
	Disks          []*virtio.Block
	Net            *virtio.Net
	Bus
}

// 同一核心内的 hart 连续编号。所有 hart 共享内存、外设和时钟。
func New(ramSize, cores, threadsPerCore int) *Machine {
	count := cores * threadsPerCore
	m := &Machine{
		Model:          "MyRV64",
		Harts:          make([]Hart, count),
		ThreadsPerCore: threadsPerCore,
		Bus: Bus{
			RAM:   memory.RAM{Base: 0x80000000, Data: make([]byte, ramSize)},
			CLINT: CLINT{Base: 0x02000000, MTimeCmp: make([]uint64, count), MSIP: make([]bool, count)},
			PLIC:  PLIC{Base: 0x0c000000, Contexts: make([]PLICContext, 2*count)},
			RTC:   RTC{base: uint64(time.Now().UnixNano())},
			UART:  UART{Base: 0x10000000, IRQ: 10},
		},
	}
	for id := range m.Harts {
		h := &m.Harts[id]
		h.HartID = uint64(id)
		h.Reset(m.RAM.Base, &m.Bus)
		m.CLINT.MTimeCmp[id] = ^uint64(0)
	}
	return m
}

// AttachDisk 接管已打开的文件，失败时也会关闭它。
func (m *Machine) AttachDisk(file *os.File, readOnly bool) error {
	n := len(m.Disks)
	if n >= maxDisks {
		file.Close()
		return fmt.Errorf("最多接入 8 块 VirtIO 磁盘")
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
	disk.Serial = fmt.Sprintf("MyRV64-disk%d", n)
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
	m.attach(maxDisks, &m.Net.Device)
}

// 先汇总外设中断，CPU 在执行下一条指令前决定是否进入中断处理程序。
func (m *Machine) signals(id int) {
	m.ioChanged = false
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

// Run 给每个 hart 一小段执行时间。依次执行可保证共享 RAM 和设备无需加锁。
func (m *Machine) Run(quantum int) (idleTicks uint64, err error) {
	for id := range m.Harts {
		h := &m.Harts[id]
		for i := range quantum {
			h.Time = m.CLINT.MTime
			// 键盘与网卡只在轮次之间输入。轮内只有 MMIO、定时器或 RTC 能改变外设中断。
			if i == 0 || m.ioChanged || m.RTC.armed || h.Time == m.CLINT.MTimeCmp[id] || h.Time == 0 {
				m.signals(id)
				// WFI 会结束当前轮。下轮重新采样中断后再判断能否唤醒。
				if h.waiting && h.EnabledInterrupts() == 0 {
					break
				}
			}
			h.waiting, err = h.Step()
			if err != nil {
				return 0, fmt.Errorf("hart %d PC=%#x %w", id, h.PC, err)
			}
			m.CLINT.MTime++
			if m.Stopped {
				return 0, nil
			}
			if h.waiting {
				break
			}
		}
	}
	return m.advanceClock(), nil
}

// 后执行的 hart 可能唤醒前面的 hart。全部仍在等待时才能快进，最多跳过 10 ms。
func (m *Machine) advanceClock() uint64 {
	ticks := uint64(Timebase / 100)
	for id := range m.Harts {
		h := &m.Harts[id]
		if !h.waiting {
			return 0
		}
		m.signals(id)
		if h.EnabledInterrupts() != 0 {
			return 0
		}
		if cmp := m.CLINT.MTimeCmp[id]; cmp > m.CLINT.MTime {
			ticks = min(ticks, cmp-m.CLINT.MTime)
		}
	}
	if m.RTC.armed {
		// 当前时基为 1 GHz，RTC 的纳秒差就是还要等待的 tick 数。
		ticks = min(ticks, m.RTC.alarm-m.RTC.now(m.CLINT.MTime))
	}
	m.CLINT.MTime += ticks
	return ticks
}
