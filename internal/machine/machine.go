// Package machine 将多个 RV64 硬件线程、内存和外设连接为一台计算机。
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
	MaxHarts     = 64 // RAM 的 LR/SC 保留位图每个 hart 占一位。
)

type Machine struct {
	Model          string
	Harts          []Hart
	ThreadsPerCore int
	HardwareAD     bool
	Disks          []*virtio.Block
	Net            *virtio.Net
	GPU            *virtio.GPU
	Keyboard       *virtio.Input
	Pointer        *virtio.Input
	Sound          *virtio.Sound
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

// 隔离网卡先枚举。Cuttlefish 会重命名 eth0，随后使用 eth1。
func (m *Machine) AttachNet(index int, mac [6]byte, isolated bool) {
	slots := [MaxNICs]int{netSlot, extraNetSlot, extraNetSlot + 1}
	n := virtio.NewNet(mac)
	if isolated {
		n.Isolate()
	} else {
		m.Net = n
	}
	m.attach(slots[index], &n.Device)
}

func (m *Machine) AttachDisplay(width, height, hz int, touchscreen bool) {
	dpi := 96
	if touchscreen {
		m.Pointer = virtio.NewTouchscreen()
		dpi = 160
		if width >= 480 {
			dpi = 240
		}
	} else {
		m.Pointer = virtio.NewPointer()
	}
	m.GPU = virtio.NewGPU(width, height, hz, dpi)
	m.Keyboard = virtio.NewKeyboard()
	m.attach(gpuSlot, &m.GPU.Device)
	m.attach(keyboardSlot, &m.Keyboard.Device)
	m.attach(pointerSlot, &m.Pointer.Device)
}

func (m *Machine) AttachSound(microphone bool) {
	m.Sound = virtio.NewSound(microphone)
	m.attach(soundSlot, &m.Sound.Device)
}

func (m *Machine) AttachConsole(ports int, androidSensors bool) {
	m.attach(consoleSlot, virtio.NewConsole(ports, androidSensors))
}

func (m *Machine) AttachRNG() {
	m.attach(rngSlot, virtio.NewRNG())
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
	m.Harts[id].SetSupervisorTime(m.CLINT.MTime)
}
