package cpu

import "testing"

func TestInterruptPriorityAndDelegation(t *testing.T) {
	c, r := setup()
	c.writeCSR(mie, 0xaaa)
	c.writeCSR(mideleg, ssip|stip|seip)
	c.writeCSR(mip, stip|ssip)
	c.SetSignals(123, true, true, true, true)
	if c.interrupt() != nil {
		t.Fatal("MIE=0 时不应打断 M 模式")
	}
	c.CSR[mtvec] = r.Base + 65 // Vectored
	c.CSR[stvec] = r.Base + 128
	c.Priv = ModeS
	if _, err := c.Step(r); err != nil {
		t.Fatal(err)
	}
	if c.Priv != ModeM || c.PC != r.Base+64+4*11 || c.CSR[mcause] != interruptBit|11 ||
		c.CSR[mepc] != r.Base || c.CSR[minstret] != 0 {
		t.Fatal("MEI 的中断入口或优先级错误")
	}
	c.SetSignals(124, true, true, false, true)
	runWord(t, c, r, 0x30200073)
	if c.PC != r.Base || c.Priv != ModeS || c.interrupt().Code != interruptBit|3 {
		t.Fatal("MRET 或 MSI 优先级错误")
	}
	c.SetSignals(125, false, true, false, true)
	if c.interrupt().Code != interruptBit|7 {
		t.Fatal("应先响应 M 模式定时器")
	}
	c.SetSignals(126, false, false, false, true)
	if c.interrupt() != nil {
		t.Fatal("SIE=0 应屏蔽委托给 S 的中断")
	}
	c.Priv = ModeU
	if _, err := c.Step(r); err != nil {
		t.Fatal(err)
	}
	if c.Priv != ModeS || c.PC != r.Base+128 || c.CSR[scause] != interruptBit|9 || c.CSR[sepc] != r.Base {
		t.Fatal("SEI 未从 U 陷入 S")
	}
	if v, _ := c.readCSR(sip); v != seip|stip|ssip {
		t.Fatalf("sip=%#x", v)
	}
}

func TestExternalLevelNotWrittenBack(t *testing.T) {
	c, r := setup()
	c.SetSignals(40, false, false, false, true)
	runWord(t, c, r, 0x344161f3) // csrrsi x3, mip, 2
	if c.X[3] != seip {
		t.Fatal("没有读到外设电平")
	}
	c.SetSignals(41, false, false, false, false)
	if c.pending() != ssip {
		t.Fatal("SEIP 电平被错误地写回 mip")
	}
	runWord(t, c, r, 0xc01021f3) // rdtime x3
	if c.X[3] != 41 {
		t.Fatal("time 未反映 CLINT")
	}
}
