package machine

import (
	"bytes"
	"encoding/binary"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/lwy183178053/RISCV_Emulator/internal/cpu"
)

// 短程序从复位地址开始执行。测试结束后回收各 hart 的 goroutine。
func testMachine(t testing.TB, size, cores int, words ...uint64) *Machine {
	t.Helper()
	m := New(size, cores, 1)
	t.Cleanup(m.Close)
	for i, word := range words {
		if err := m.Write(m.RAM.Base+uint64(i)*4, 4, word); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func runSteps(t *testing.T, m *Machine, count int) uint64 {
	t.Helper()
	idle, err := m.Run(count)
	if err != nil {
		t.Fatal(err)
	}
	return idle
}

func TestTimerCSR(t *testing.T) {
	m := New(4096, 1, 1)
	h := &m.Harts[0]
	base := h.PC
	h.CSR[0x305] = base + 64 // mtvec
	h.CSR[0x30a] = 1 << 63   // menvcfg.STCE
	h.CSR[0x300] |= 1 << 3   // mstatus.MIE
	h.CSR[0x304] = 1 << 5    // mie.STIE
	h.X[1] = 2
	m.Write(base, 4, 0x14d09073) // csrw stimecmp,x1
	m.Write(base+4, 4, 0x00110113)
	m.Write(base+8, 4, 0x00110113)
	runSteps(t, m, 3)
	if h.PC != base+64 || h.X[2] != 1 || h.CSR[0x342] != 1<<63|5 || h.CSR[0x341] != base+8 {
		t.Fatalf("写比较器后未在第 2 步准时中断，PC=%x x2=%d", h.PC, h.X[2])
	}
}

func TestUART(t *testing.T) {
	m := New(64, 1, 1)
	u, h := &m.UART, &m.Harts[0]
	if err := m.Write(u.Base, 1, 'A'); err != nil || string(u.TX) != "A" {
		t.Fatal("串口发送失败", err)
	}
	// 外设地址不能取指，否则会意外消耗串口输入。
	u.RX = []byte{'B'}
	h.PC = u.Base
	if _, err := m.Run(1); err == nil || len(u.RX) != 1 {
		t.Fatal("取指不应消耗串口输入")
	}
	m.Write(u.Base+1, 1, 1)
	m.PLIC.Priority[u.IRQ] = 1
	m.PLIC.Contexts[1].Enabled = 1 << u.IRQ
	h.Priv = cpu.ModeU
	h.CSR[0x303], h.CSR[0x304] = 1<<9, 1<<9 // mideleg、mie
	h.CSR[0x105] = m.RAM.Base               // stvec
	runSteps(t, m, 1)
	if h.Priv != cpu.ModeS || h.PC != m.RAM.Base {
		t.Fatal("串口中断未进入 S 模式")
	}
	if v, err := m.Read(u.Base, 1); err != nil || v != 'B' || u.interrupt() {
		t.Fatal("串口接收失败", err)
	}
}

func TestCachedUART(t *testing.T) {
	// 重复两次 LBU、SB。第二次命中 TLB 仍须经过串口。
	const lbu, sb = 0x0000c103, 0x00208023
	m := testMachine(t, 4096, 1, lbu, sb, lbu, sb)
	m.Harts[0].X[1] = m.UART.Base
	m.UART.RX = []byte("AB")
	runSteps(t, m, 4)
	if string(m.UART.TX) != "AB" {
		t.Fatalf("串口回显 %q，期望 AB", m.UART.TX)
	}
}

// 开启 M 模式定时器中断，处理程序入口统一放在复位地址之后 32 字节处。
func enableTimer(m *Machine) *Hart {
	h := &m.Harts[0]
	h.CSR[0x300] |= 8
	h.CSR[0x304], h.CSR[0x305] = 1<<7, m.RAM.Base+32
	return h
}

func TestCLINT(t *testing.T) {
	m := testMachine(t, 64, 1, 0x10500073) // wfi
	if err := m.Write(m.CLINT.Base+0x4000, 8, 1234); err != nil {
		t.Fatal(err)
	}
	if err := m.Write(m.CLINT.Base+0xbffc, 4, 1); err != nil {
		t.Fatal(err)
	}
	if m.CLINT.MTime != 1<<32 {
		t.Fatal("mtime 高半部写入错误")
	}
	m.Write(m.CLINT.Base+0xbff8, 8, 0)
	h := enableTimer(m)
	idle := runSteps(t, m, 1)
	if idle != 1233 || m.CLINT.MTime != 1 {
		t.Fatalf("WFI 空闲时长 %d，mtime=%d", idle, m.CLINT.MTime)
	}
	m.CLINT.MTime += idle
	runSteps(t, m, 1)
	if h.CSR[0x342] != 1<<63|7 || h.CSR[0x341] != m.RAM.Base+4 {
		t.Fatal("定时器中断原因或返回地址错误")
	}
	m.Write(m.CLINT.Base, 4, 1)
	if !m.CLINT.MSIP[0] {
		t.Fatal("MSIP 未生效")
	}
	if _, err := m.Read(m.CLINT.Base+0x4004, 8); err == nil {
		t.Fatal("未对齐的比较值访问")
	}
}

func TestTimerDuringQuantum(t *testing.T) {
	m := testMachine(t, 64, 1, 0x00000013, 0xc01021f3) // nop，rdtime x3
	c := enableTimer(m)
	m.CLINT.MTime, m.CLINT.MTimeCmp[0] = 40, 42
	runSteps(t, m, 3)
	if c.X[3] != 41 || c.CSR[0x341] != m.RAM.Base+8 || c.CSR[0x342] != 1<<63|7 {
		t.Fatal("同一轮内应逐步更新 time，并在比较值到达时中断")
	}
}

func TestTimerDuringStackStores(t *testing.T) {
	m := New(8192, 1, 1)
	c := enableTimer(m)
	base := c.PC
	c.X[2], c.X[3], c.X[4] = base+4096, 33, 44
	// 四条 C.SDSP 依次保存 x1～x4。第一条填充 TLB，定时器在第三条后到期。
	m.Write(base, 8, 0xec12e80ee40ae006)
	m.CLINT.MTimeCmp[0] = 3
	runSteps(t, m, 4)
	third, _ := m.Read(c.X[2]+16, 8)
	fourth, _ := m.Read(c.X[2]+24, 8)
	if third != 33 || fourth != 0 || c.CSR[0x341] != base+6 || c.CSR[0xb02] != 3 || c.CSR[0xb00] != 4 {
		t.Fatal("连续压栈必须在定时器中断前停下，按实际完成条数计数")
	}
}

// 已挂起时打开中断，或已打开中断时写 MSIP，都要在下一条指令前进入陷阱。
func TestSoftwareInterruptDuringQuantum(t *testing.T) {
	const enable, send = 0x30046073, 0x0020a023 // csrsi mstatus, 8 和 sw x2, 0(x1)
	for _, code := range []uint64{enable, send} {
		m := testMachine(t, 4096, 1, code, 0x00118193) // 第二条为 addi x3,x3,1
		c := &m.Harts[0]
		base := c.PC
		c.CSR[0x304], c.CSR[0x305] = 8, base+32
		if code == enable {
			m.CLINT.MSIP[0] = true
		} else {
			c.CSR[0x300] |= 8
			c.X[1], c.X[2] = m.CLINT.Base, 1
		}
		runSteps(t, m, 2)
		if c.X[3] != 0 || c.CSR[0x341] != base+4 || c.CSR[0x342] != 1<<63|3 {
			t.Fatalf("执行 %#x 后未立即响应软件中断，PC=%#x", code, c.PC)
		}
	}
}

func TestHartWake(t *testing.T) {
	m := testMachine(t, 64, 2, 0x10500073, 0x00108093) // wfi，addi x1,x1,1
	for i := range m.Harts {
		m.Harts[i].CSR[0x304] = 1 << 3 // 允许机器软件中断，全局中断仍关闭
	}
	m.Write(m.CLINT.Base+0x4008, 8, 100)
	if idle := runSteps(t, m, 1); idle != 99 || m.CLINT.MTime != 1 {
		t.Fatal("两条并行的 WFI 只计一个时钟刻度")
	}
	m.Write(m.CLINT.Base+4, 4, 1) // 只唤醒 hart 1
	runSteps(t, m, 1)
	if !m.Harts[0].waiting || m.Harts[1].X[1] != 1 {
		t.Fatal("软件中断唤醒目标错误")
	}
	// hart 1 一直忙等。两次分别覆盖 hart 0 已在休眠和刚执行 WFI 的情况。
	m.Write(m.RAM.Base+8, 4, 0x0000006f) // jal x0, 0
	h := &m.Harts[0]
	h.CSR[0x304] = 1 << 7
	for i, deadline := range []uint64{5, 12} {
		m.CLINT.MTimeCmp[0] = deadline
		runSteps(t, m, 1024)
		if m.CLINT.MTime != deadline {
			t.Fatalf("跳过了 hart 0 的定时器，mtime=%d，期望 %d", m.CLINT.MTime, deadline)
		}
		runSteps(t, m, 1)
		if h.X[1] != uint64(i+1) {
			t.Fatal("定时器未唤醒 hart 0")
		}
		h.PC = m.RAM.Base // 下一轮从 WFI 开始
	}
}

func TestRTC(t *testing.T) {
	m := New(64, 1, 1)
	m.RTC.base = 0xffffffff
	lo, _ := m.Read(rtcBase, 4)
	m.CLINT.MTime++
	hi, _ := m.Read(rtcBase+4, 4)
	if lo != 0xffffffff || hi != 0 {
		t.Fatal("读低位应同时锁存高位")
	}
	m.Write(rtcBase+12, 4, 1)
	m.Write(rtcBase+8, 4, 1)
	m.Write(rtcBase+16, 4, 1)
	m.Harts[0].waiting = true
	if m.RTC.interrupt(1) || m.idleTicks() != 1 || !m.RTC.interrupt(2) {
		t.Fatal("RTC 闹钟未在预期时刻触发")
	}
	m.Write(rtcBase+28, 4, 1)
	if m.RTC.interrupt(3) {
		t.Fatal("RTC 中断没有清除")
	}
}

func TestAlarmDuringQuantum(t *testing.T) {
	m := testMachine(t, 64, 1, 0x0000006f) // jal x0, 0
	m.RTC = RTC{armed: true, enabled: true, alarm: 5}
	runSteps(t, m, 3)
	if m.RTC.pending {
		t.Fatal("闹钟提前触发")
	}
	runSteps(t, m, 4)
	if m.RTC.armed || m.PLIC.Pending&(1<<rtcIRQ) == 0 {
		t.Fatal("轮次中间到期的闹钟未送达 PLIC")
	}
}

func TestPLIC(t *testing.T) {
	m := New(16, 2, 1)
	p := &m.PLIC
	for _, id := range []uint32{10, 11, 38} {
		m.Write(p.Base+uint64(id)*4, 4, 2)
		p.raise(id)
	}
	m.Write(p.Base+0x2080, 4, 1<<10|1<<11)
	m.Write(p.Base+0x2084, 4, 1<<6)
	m.Write(p.Base+0x201000, 4, 2)
	if p.notify(&p.Contexts[1]) {
		t.Fatal("阈值未生效")
	}
	claim := p.Base + 0x201004
	if id, err := m.Read(claim, 4); err != nil || id != 10 {
		t.Fatalf("claim=%d %v", id, err)
	}
	p.raise(10)
	if p.Pending&(1<<10) != 0 {
		t.Fatal("已领取的中断不能重复排队")
	}
	m.Write(claim, 4, 10)
	p.raise(10)
	if p.Pending&(1<<10) == 0 {
		t.Fatal("完成后应可重新挂起")
	}
	m.Write(p.Base+38*4, 4, 3)
	if !p.notify(&p.Contexts[1]) || p.notify(&p.Contexts[0]) {
		t.Fatal("中断目标错误")
	}
	if id, _ := m.Read(claim, 4); id != 38 {
		t.Fatalf("优先级错误 %d", id)
	}
	m.Write(p.Base+0x2180, 4, 1<<11) // hart 1 的 S 模式
	if id, _ := m.Read(p.Base+0x203004, 4); id != 11 || p.Pending&(1<<11) != 0 {
		t.Fatal("其他 hart 领取中断后应清除全局 pending")
	}
}

func TestBootLayout(t *testing.T) {
	m := New(64<<20, 2, 2)
	if err := m.Boot([]byte{0x13}, []byte{0x34, 0x12}); err != nil {
		t.Fatal(err)
	}
	c := &m.Harts[0]
	for id := range m.Harts {
		h := &m.Harts[id]
		if h.Priv != cpu.ModeM || h.HartID != uint64(id) || h.X[10] != h.HartID ||
			h.PC != m.RAM.Base || h.X[11] != c.X[11] || h.X[12] != c.X[12] {
			t.Fatalf("hart %d 固件入口错误", id)
		}
	}
	blob := m.RAM.Data[c.X[11]-m.RAM.Base:]
	if binary.BigEndian.Uint32(blob) != 0xd00dfeed {
		t.Fatal("DTB 头错误")
	}
	entry, _ := m.Read(c.X[12]+16, 8)
	mode, _ := m.Read(c.X[12]+24, 8)
	if entry != 0x80200000 || mode != uint64(cpu.ModeS) {
		t.Fatal("OpenSBI 应进入 S 模式执行 U-Boot")
	}
	if v, _ := m.Read(entry, 2); v != 0x1234 {
		t.Fatal("U-Boot 入口代码错误")
	}
	if !bytes.Contains(blob, []byte("\x00svade\x00")) {
		t.Fatal("默认设备树缺少 Svade")
	}
	m.HardwareAD = true
	if err := m.Boot([]byte{0x13}, []byte{0x34}); err != nil || bytes.Contains(m.DeviceTree(), []byte("svade")) {
		t.Fatal("硬件更新 A/D 时不能声明 Svade", err)
	}
	for id := range m.Harts {
		if !m.Harts[id].HardwareAD {
			t.Fatal("所有 hart 必须采用同一种 A/D 策略")
		}
	}
	if m.Boot([]byte{1}, nil) == nil {
		t.Fatal("不能缺少引导程序")
	}
}

func TestBoot64Harts(t *testing.T) {
	m := New(8<<20, 32, 2)
	defer m.Close()
	if err := m.Boot([]byte{0x13}, []byte{0x34, 0x12}); err != nil {
		t.Fatal(err)
	}
	h := &m.Harts[63]
	entry, _ := m.Read(h.X[12]+16, 8)
	if h.X[10] != 63 || h.PC != 0x80400000 || entry != 0x80200000 || h.X[11] < h.PC+(2<<20) {
		t.Fatalf("hart 63 引导地址错误，pc=%#x a0=%d a1=%#x U-Boot=%#x", h.PC, h.X[10], h.X[11], entry)
	}
	if v, _ := m.Read(h.PC, 1); v != 0x13 {
		t.Fatal("OpenSBI 没有加载到复位地址")
	}
	if err := m.Boot([]byte{1}, make([]byte, (2<<20)+1)); err == nil {
		t.Fatal("应拒绝 OpenSBI 与设备树重叠的布局")
	}
}

// 每个 hart 都读到 time 后才能继续。退回串行调度会被 synctest 报告为死锁。
type rendezvous struct {
	*Bus
	ready *sync.WaitGroup
}

func (b rendezvous) Time() uint64 {
	b.ready.Done()
	b.ready.Wait()
	return b.Bus.Time()
}

func TestParallelHarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New(8192, 2, 2)
		defer m.Close()
		base := m.RAM.Base
		m.Write(base, 4, 0xc0102273)   // rdtime x4
		m.Write(base+4, 4, 0x0020b1af) // amoadd.d x3, x2, (x1)
		m.Write(base+8, 4, 0xffdff06f) // jal x0, -4
		m.CLINT.MTime = 100
		var ready sync.WaitGroup
		ready.Add(len(m.Harts))
		for i := range m.Harts {
			h := &m.Harts[i]
			h.Reset(base, rendezvous{&h.port, &ready})
			h.X[1], h.X[2] = base+4096, 1
		}
		// 同一组 goroutine 连续运行两轮，竞争同一个计数器。
		runSteps(t, m, 1025)
		runSteps(t, m, 1024)
		if v, _ := m.Read(base+4096, 8); v != 4*1024 || m.CLINT.MTime != 100+2049 {
			t.Fatalf("计数=%d，mtime=%d", v, m.CLINT.MTime)
		}
		for i := range m.Harts {
			if m.Harts[i].X[4] != 100 {
				t.Fatal("各 hart 应读到同一轮的起始时间")
			}
		}
		// hart 0 休眠，上一轮使用工作 goroutine 的 hart 1 接手主循环。
		m.Harts[0].waiting = true
		runSteps(t, m, 2)
		if v, _ := m.Read(base+4096, 8); v != 4*1024+3 {
			t.Fatalf("剩余三个 hart 应分别加一，计数=%d", v)
		}
	})
}

func TestWriteAndWake(t *testing.T) {
	m := testMachine(t, 8192, 2, 0x10500073, 0x00108093) // wfi，addi x1,x1,1
	base := m.RAM.Base
	m.Write(base+4096, 4, 0x0000a223) // sw x0, 4(x1)，缓存同一页的写权限
	m.Write(base+4100, 4, 0x0020a023) // sw x2, 0(x1)
	m.Write(base+4104, 4, 0x0041a023) // sw x4, 0(x3)
	m.Write(base+4108, 4, 0x10500073) // wfi
	a, b := &m.Harts[0], &m.Harts[1]
	a.PC = base + 4096
	a.X[1], a.X[2] = base+4, 0x00708093 // addi x1, x1, 7
	b.CSR[0x304] = 1 << 3
	runSteps(t, m, 1)
	// 只有 hart 0 在运行。它改写 hart 1 已缓存的指令，然后通过 MSIP 唤醒它。
	a.X[3], a.X[4] = m.CLINT.Base+4, 1
	if idle := runSteps(t, m, 3); idle != 0 {
		t.Fatalf("软件中断未送达，idle=%d", idle)
	}
	runSteps(t, m, 1)
	if b.X[1] != 7 || !a.waiting {
		t.Fatalf("唤醒后未执行新指令，x1=%d", b.X[1])
	}
}

const lrW, scW = 0x1000a1af, 0x1820a1af // lr.w x3,(x1) 和 sc.w x3,x2,(x1)

func TestSharedReservation(t *testing.T) {
	m := testMachine(t, 64, 2, lrW, scW)
	for id := range m.Harts {
		m.Harts[id].X[1] = m.RAM.Base + 32
		m.Harts[id].X[2] = uint64(id + 1)
	}
	// 第一轮同时保留，第二轮竞争写回，任一 hart 都可能先获得锁。
	runSteps(t, m, 1)
	runSteps(t, m, 1)
	v, _ := m.Read(m.RAM.Base+32, 4)
	if (v != 1 && v != 2) || m.Harts[v-1].X[3] != 0 || m.Harts[2-v].X[3] != 1 {
		t.Fatal("另一 hart 的写入应使 LR 保留失效")
	}
}

func TestReservationRange(t *testing.T) {
	for _, n := range []int{1, 2} {
		m := testMachine(t, 8192, n, lrW, scW)
		base := m.RAM.Base
		h := &m.Harts[0]
		h.X[1] = base + 0x1000
		check := func(offset uint64, size int, want uint64) {
			t.Helper()
			h.PC = base
			if _, err := h.Step(); err != nil {
				t.Fatal(err)
			}
			// 另一 hart 或设备即使写回相同值，也必须使重叠的保留失效。
			if err := m.Write(h.X[1]+offset, size, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := h.Step(); err != nil || h.X[3] != want {
				t.Fatalf("%d hart，偏移 %#x，SC=%d，期望 %d，%v", n, offset, h.X[3], want, err)
			}
		}
		for range 100 {
			check(0x100, 4, 0)
		}
		check(64, 8, 0)
		check(63, 2, 1)
		check(0, 4, 1)
	}
}

func BenchmarkRun(b *testing.B)     { benchmarkRun(b, 1) }
func BenchmarkRunFour(b *testing.B) { benchmarkRun(b, 4) }

// 各 hart 共用代码，各自访问一页数据。每轮与虚拟机使用相同的执行预算。
func benchmarkRun(b *testing.B, harts int) {
	const steps = DefaultQuantum
	const add, loop = 0x00108093, 0xff5ff06f // addi x1, x1, 1 和 jal x0, -12
	for _, tc := range []struct {
		name string
		code [4]uint64
	}{
		{"Integer", [4]uint64{add, add, add, loop}},
		{"Memory", [4]uint64{0x00013083, add, 0x00113023, loop}}, // ld、addi、sd、jal
		// 每个 32 位字包含两条压缩指令，先执行 4 条 C.SDSP，再执行 3 条 C.LDSP 和 C.J。
		{"Stack", [4]uint64{0xe422e006, 0xec4ae826, 0x642264c2, 0xbfcd6082}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			m := testMachine(b, (harts+1)*4096, harts, tc.code[:]...)
			for i := range m.Harts {
				m.Harts[i].X[2] = m.RAM.Base + uint64(i+1)*4096
			}
			for b.Loop() {
				if _, err := m.Run(steps); err != nil {
					b.Fatal(err)
				}
			}
			var retired uint64
			for i := range m.Harts {
				h := &m.Harts[i]
				if h.CSR[0xb02] != uint64(b.N)*steps || h.PC != m.RAM.Base {
					b.Fatalf("hart %d 指令数或循环终点错误，minstret=%d PC=%#x", i, h.CSR[0xb02], h.PC)
				}
				retired += h.CSR[0xb02]
			}
			b.ReportMetric(float64(retired)/b.Elapsed().Seconds()/1e6, "MIPS")
		})
	}
}
