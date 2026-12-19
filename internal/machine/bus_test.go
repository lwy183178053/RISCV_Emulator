package machine

import (
	"encoding/binary"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/cpu"
)

func TestUARTProgram(t *testing.T) {
	m := New(32)
	m.UART.RX = []byte{'A'}
	// lui x1,0x10000; lbu x2,0(x1); sb x2,0(x1)
	for _, insn := range []uint64{0x100000b7, 0x0000c103, 0x00208023} {
		if err := m.RAM.Write(m.CPU.PC, 4, insn); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if string(m.UART.TX) != "A" || len(m.UART.RX) != 0 {
		t.Fatal("串口回显错误")
	}
	if _, err := m.Read(m.UART.Base, 4); err == nil {
		t.Fatal("不应支持 32 位 UART 访问")
	}
	if err := m.Write(0xdeadbeef, 4, 1); err == nil {
		t.Fatal("地址未映射")
	}
	m.CPU.PC = m.UART.Base
	m.UART.RX = []byte{'B'}
	if _, err := m.Step(); err == nil || len(m.UART.RX) != 1 {
		t.Fatal("取指不应消耗串口输入")
	}
}

// 模拟一次键盘输入。用户程序尚未执行，CPU 先进入 S 模式处理串口中断。
func TestUARTInterrupt(t *testing.T) {
	m := New(64)
	base := m.RAM.Base
	c := &m.CPU
	c.Priv = cpu.ModeU
	c.CSR[0x3b0] = (1 << 54) - 1 // pmpaddr0
	c.CSR[0x3a0] = 0x1f          // pmpcfg0，允许 S/U 访问整段物理地址
	c.CSR[0x303] = 1 << 9        // mideleg，委托 S 级外部中断
	c.CSR[0x304] = 1 << 9        // mie，使能 SEIE
	c.CSR[0x105] = base + 32     // stvec，内核中断处理程序
	c.X[5] = m.PLIC.Base + 0x201004
	c.X[6] = m.UART.Base
	m.PLIC.Priority[m.UART.IRQ] = 1
	m.PLIC.S.Enabled = 1 << m.UART.IRQ
	if err := m.Write(m.UART.Base+1, 1, 1); err != nil { // UART 接收中断使能
		t.Fatal(err)
	}
	m.UART.RX = []byte{'A'}

	m.RAM.Write(base, 4, 0x02a00093) // 用户程序 addi x1, x0, 42
	for i, word := range []uint64{
		0x0002a503, // lw  x10, 0(x5)  领取中断号
		0x00034583, // lbu x11, 0(x6)  取出串口字节
		0x00a2a023, // sw  x10, 0(x5)  通知 PLIC 完成
		0x10200073, // sret            回到用户程序
	} {
		m.RAM.Write(base+32+4*uint64(i), 4, word)
	}
	for _, want := range []string{"IRQ SEI", "LW", "LBU", "SW", "SRET", "ADDI"} {
		got, err := m.Step()
		if err != nil || got.Name != want {
			t.Fatalf("期望 %s，实际 %s %v", want, got.Name, err)
		}
		t.Logf("PC=%#x  %-7s → PC=%#x  权限=%02b", got.PC, got.Name, c.PC, c.Priv)
	}
	if c.Priv != cpu.ModeU || c.X[1] != 42 || c.X[10] != uint64(m.UART.IRQ) || c.X[11] != 'A' ||
		m.PLIC.active != 0 || m.PLIC.Pending != 0 || len(m.UART.RX) != 0 {
		t.Fatal("串口中断处理后未恢复到正确状态")
	}
}

func TestCLINT(t *testing.T) {
	m := New(64)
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
	m.CPU.CSR[0x300] |= 8
	m.CPU.CSR[0x304] = 1 << 7
	m.CPU.CSR[0x305] = m.RAM.Base + 32
	if _, err := m.Step(); err != nil || m.CLINT.MTime != 1234 {
		t.Fatalf("WFI %v", err)
	}
	if _, err := m.Step(); err != nil || m.CPU.CSR[0x342] != 1<<63|7 || m.CPU.CSR[0x341] != m.RAM.Base+4 {
		t.Fatalf("MTI %v", err)
	}
	m.Write(m.CLINT.Base, 4, 1)
	if !m.CLINT.MSIP {
		t.Fatal("MSIP 未生效")
	}
	if _, err := m.Read(m.CLINT.Base+0x4004, 8); err == nil {
		t.Fatal("未对齐的比较值访问")
	}
}

func TestPLIC(t *testing.T) {
	m := New(16)
	p := &m.PLIC
	for _, id := range []uint32{10, 11, 38} {
		m.Write(p.Base+uint64(id)*4, 4, 2)
		p.raise(id)
	}
	m.Write(p.Base+0x2080, 4, 1<<10|1<<11)
	m.Write(p.Base+0x2084, 4, 1<<6)
	m.Write(p.Base+0x201000, 4, 2)
	if p.notify(&p.S) {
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
	if !p.notify(&p.S) || p.notify(&p.M) {
		t.Fatal("中断目标错误")
	}
	if id, _ := m.Read(claim, 4); id != 38 {
		t.Fatalf("优先级错误 %d", id)
	}
}

func TestBootLayout(t *testing.T) {
	m := New(64 << 20)
	kernel := make([]byte, 64)
	binary.LittleEndian.PutUint64(kernel[8:], 2<<20)
	binary.LittleEndian.PutUint32(kernel[56:], 0x05435352)
	if err := m.Boot([]byte{0x13}, kernel, []byte("abc"), "console=ttyS0"); err != nil {
		t.Fatal(err)
	}
	c := &m.CPU
	if c.Priv != cpu.ModeM || c.X[10] != 0 || c.PC != m.RAM.Base {
		t.Fatal("固件入口错误")
	}
	blob := m.RAM.Data[c.X[11]-m.RAM.Base:]
	if binary.BigEndian.Uint32(blob) != 0xd00dfeed {
		t.Fatal("DTB 头错误")
	}
	if v, _ := m.Read(c.X[12]+16, 8); v != 0x80200000 {
		t.Fatal("fw_dynamic 跳转地址错误")
	}
	if v, _ := m.Read(c.X[11]-4096, 4); v != 0x636261 {
		t.Fatal("initrd 地址错误")
	}
	binary.LittleEndian.PutUint64(kernel[16:], 63<<20)
	if m.Boot([]byte{1}, kernel, nil, "") == nil {
		t.Fatal("内核与 DTB 重叠")
	}
}
