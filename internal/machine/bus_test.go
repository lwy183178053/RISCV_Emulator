package machine

import (
	"encoding/binary"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/cpu"
)

func TestUART(t *testing.T) {
	m := New(64)
	u := &m.UART
	if err := m.Write(u.Base, 1, 'A'); err != nil || string(u.TX) != "A" {
		t.Fatal("串口发送失败", err)
	}
	// 外设地址不能取指，否则会意外消耗串口输入。
	u.RX = []byte{'B'}
	m.CPU.PC = u.Base
	if _, err := m.Step(); err == nil || len(u.RX) != 1 {
		t.Fatal("取指不应消耗串口输入")
	}
	m.Write(u.Base+1, 1, 1)
	m.PLIC.Priority[u.IRQ] = 1
	m.PLIC.S.Enabled = 1 << u.IRQ
	m.CPU.Priv = cpu.ModeU
	m.CPU.CSR[0x303] = 1 << 9     // mideleg
	m.CPU.CSR[0x304] = 1 << 9     // mie
	m.CPU.CSR[0x105] = m.RAM.Base // stvec
	if _, err := m.Step(); err != nil || m.CPU.Priv != cpu.ModeS || m.CPU.PC != m.RAM.Base {
		t.Fatal("串口中断未进入 S 模式", err)
	}
	if v, err := m.Read(u.Base, 1); err != nil || v != 'B' || u.interrupt() {
		t.Fatal("串口接收失败", err)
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
