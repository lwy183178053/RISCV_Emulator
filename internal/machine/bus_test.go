package machine

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/cpu"
)

func TestUART(t *testing.T) {
	m := New(64, 1, 1)
	u := &m.UART
	if err := m.Write(u.Base, 1, 'A'); err != nil || string(u.TX) != "A" {
		t.Fatal("串口发送失败", err)
	}
	// 外设地址不能取指，否则会意外消耗串口输入。
	u.RX = []byte{'B'}
	m.Harts[0].PC = u.Base
	if _, err := m.Run(1); err == nil || len(u.RX) != 1 {
		t.Fatal("取指不应消耗串口输入")
	}
	m.Write(u.Base+1, 1, 1)
	m.PLIC.Priority[u.IRQ] = 1
	m.PLIC.Contexts[1].Enabled = 1 << u.IRQ
	m.Harts[0].Priv = cpu.ModeU
	m.Harts[0].CSR[0x303] = 1 << 9     // mideleg
	m.Harts[0].CSR[0x304] = 1 << 9     // mie
	m.Harts[0].CSR[0x105] = m.RAM.Base // stvec
	if _, err := m.Run(1); err != nil || m.Harts[0].Priv != cpu.ModeS || m.Harts[0].PC != m.RAM.Base {
		t.Fatal("串口中断未进入 S 模式", err)
	}
	if v, err := m.Read(u.Base, 1); err != nil || v != 'B' || u.interrupt() {
		t.Fatal("串口接收失败", err)
	}
}

func TestCachedUART(t *testing.T) {
	m := New(4096, 1, 1)
	m.Harts[0].X[1] = m.UART.Base
	m.UART.RX = []byte("AB")
	// 重复两次 LBU、SB。第二次命中 TLB 仍须经过串口，不能按普通内存访问。
	for i := range 2 {
		addr := m.RAM.Base + uint64(i)*8
		m.Write(addr, 4, 0x0000c103)   // lbu x2, 0(x1)
		m.Write(addr+4, 4, 0x00208023) // sb x2, 0(x1)
	}
	if _, err := m.Run(4); err != nil || string(m.UART.TX) != "AB" {
		t.Fatalf("串口回显 %q，错误 %v", m.UART.TX, err)
	}
}

func TestCLINT(t *testing.T) {
	m := New(64, 1, 1)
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
	m.Write(m.RAM.Base, 4, 0x10500073) // WFI
	m.Harts[0].CSR[0x300] |= 8
	m.Harts[0].CSR[0x304] = 1 << 7
	m.Harts[0].CSR[0x305] = m.RAM.Base + 32
	idle, err := m.Run(1)
	if err != nil || idle != 1233 || m.CLINT.MTime != 1 {
		t.Fatalf("WFI %v", err)
	}
	m.CLINT.MTime += idle
	if _, err := m.Run(1); err != nil || m.Harts[0].CSR[0x342] != 1<<63|7 || m.Harts[0].CSR[0x341] != m.RAM.Base+4 {
		t.Fatalf("MTI %v", err)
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
	m := New(64, 1, 1)
	c := &m.Harts[0]
	m.CLINT.MTime, m.CLINT.MTimeCmp[0] = 40, 42
	m.Write(c.PC, 4, 0x00000013)   // nop
	m.Write(c.PC+4, 4, 0xc01021f3) // rdtime x3
	c.CSR[0x300], c.CSR[0x304], c.CSR[0x305] = 8, 1<<7, c.PC+32
	if _, err := m.Run(3); err != nil || c.X[3] != 41 || c.CSR[0x341] != m.RAM.Base+8 || c.CSR[0x342] != 1<<63|7 {
		t.Fatal("同一轮内应逐步更新 time，并在比较值到达时中断", err)
	}
}

func TestTimerDuringStackStores(t *testing.T) {
	m := New(8192, 1, 1)
	c := &m.Harts[0]
	base := c.PC
	c.X[2], c.X[3], c.X[4] = base+4096, 33, 44
	// 四条 C.SDSP 依次保存 x1～x4。第一条填充 TLB，定时器在第三条后到期。
	m.Write(base, 8, 0xec12e80ee40ae006)
	c.CSR[0x300], c.CSR[0x304], c.CSR[0x305] = 8, 1<<7, base+32
	m.CLINT.MTimeCmp[0] = 3
	if _, err := m.Run(4); err != nil {
		t.Fatal(err)
	}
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
		m := New(4096, 1, 1)
		c := &m.Harts[0]
		base := c.PC
		c.CSR[0x304], c.CSR[0x305] = 8, base+32
		if code == enable {
			m.CLINT.MSIP[0] = true
		} else {
			c.CSR[0x300] |= 8
			c.X[1], c.X[2] = m.CLINT.Base, 1
		}
		m.Write(base, 4, code)
		m.Write(base+4, 4, 0x00118193) // addi x3, x3, 1
		if _, err := m.Run(2); err != nil || c.X[3] != 0 || c.CSR[0x341] != base+4 || c.CSR[0x342] != 1<<63|3 {
			t.Fatalf("执行 %#x 后未立即响应软件中断，PC=%#x %v", code, c.PC, err)
		}
	}
}

func TestHartWake(t *testing.T) {
	m := New(64, 2, 1)
	defer m.Close()
	m.Write(m.RAM.Base, 4, 0x10500073)   // wfi
	m.Write(m.RAM.Base+4, 4, 0x00108093) // addi x1, x1, 1
	for i := range m.Harts {
		m.Harts[i].CSR[0x304] = 1 << 3 // 允许机器软件中断，全局中断仍关闭
	}
	m.Write(m.CLINT.Base+0x4008, 8, 100)
	if idle, err := m.Run(1); err != nil || idle != 99 || m.CLINT.MTime != 1 {
		t.Fatal("两条并行的 WFI 只计一个时钟刻度", err)
	}
	m.Write(m.CLINT.Base+4, 4, 1) // 只唤醒 hart 1
	if _, err := m.Run(1); err != nil || !m.Harts[0].waiting || m.Harts[1].X[1] != 1 {
		t.Fatal("软件中断唤醒目标错误", err)
	}
	// hart 1 一直忙等。两次分别覆盖 hart 0 已在休眠和刚执行 WFI 的情况。
	m.Write(m.RAM.Base+8, 4, 0x0000006f) // jal x0, 0
	h := &m.Harts[0]
	h.CSR[0x304] = 1 << 7
	for i, deadline := range []uint64{5, 12} {
		m.CLINT.MTimeCmp[0] = deadline
		if _, err := m.Run(1024); err != nil || m.CLINT.MTime != deadline {
			t.Fatalf("跳过了 hart 0 的定时器，mtime=%d，期望 %d %v", m.CLINT.MTime, deadline, err)
		}
		if _, err := m.Run(1); err != nil || h.X[1] != uint64(i+1) {
			t.Fatal("定时器未唤醒 hart 0", err)
		}
		h.PC = m.RAM.Base // 下一轮从 WFI 开始
	}
}

func TestSharedReservation(t *testing.T) {
	m := New(64, 2, 1)
	defer m.Close()
	m.Write(m.RAM.Base, 4, 0x1000a1af)   // lr.w x3, (x1)
	m.Write(m.RAM.Base+4, 4, 0x1820a1af) // sc.w x3, x2, (x1)
	for id := range m.Harts {
		m.Harts[id].X[1] = m.RAM.Base + 32
		m.Harts[id].X[2] = uint64(id + 1)
	}
	// 第一轮同时保留，第二轮竞争写回，任一 hart 都可能先获得锁。
	for range 2 {
		if _, err := m.Run(1); err != nil {
			t.Fatal(err)
		}
	}
	v, _ := m.Read(m.RAM.Base+32, 4)
	if (v != 1 && v != 2) || m.Harts[v-1].X[3] != 0 || m.Harts[2-v].X[3] != 1 {
		t.Fatal("另一 hart 的写入应使 LR 保留失效")
	}
}

func TestReservationRange(t *testing.T) {
	for _, n := range []int{1, 2} {
		m := New(8192, n, 1)
		defer m.Close()
		base := m.RAM.Base
		m.Write(base, 4, 0x1000a1af)   // lr.w x3, (x1)
		m.Write(base+4, 4, 0x1820a1af) // sc.w x3, x2, (x1)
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
	m := New(64, 1, 1)
	m.Write(m.RAM.Base, 4, 0x0000006f) // jal x0, 0
	m.RTC = RTC{armed: true, enabled: true, alarm: 5}
	if _, err := m.Run(3); err != nil || m.RTC.pending {
		t.Fatal("闹钟提前触发", err)
	}
	if _, err := m.Run(4); err != nil || m.RTC.armed || m.PLIC.Pending&(1<<rtcIRQ) == 0 {
		t.Fatal("轮次中间到期的闹钟未送达 PLIC", err)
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
