package cpu

import "testing"

func TestSupervisorTrapValues(t *testing.T) {
	s, r := paged(t)
	r.Write(r.Base+0x2000, 8, r.Base>>2|0xc0f|pteA|pteD)
	r.Write(r.Base+0x3000, 4, 0x00128293) // 虚拟地址 0 处执行 addi x5,x5,1
	s.writeCSR(medeleg, ^uint64(0))
	s.writeCSR(stvec, 0)
	s.X[1] = 0x1012
	for i, tc := range []struct{ pc, ins, cause, val uint64 }{
		{4, 0x12344002, 2, 0x4002},     // 保留的 C.LWSP，忽略下一条指令
		{4, 0xfeedffff, 2, 0xfeedffff}, // 长编码报告前 32 位
		{4, 0x1000a1af, 5, 0x1012},     // LR.W 未对齐
		{4, 0x1820a1af, 7, 0x1012},     // SC.W 未对齐
		{4, 0x0020a1af, 7, 0x1012},     // AMOADD.W 未对齐
		{4, 0x0000a183, 13, 0x1012},    // LW 缺页
		{4, 0x0020a023, 15, 0x1012},    // SW 缺页
		{0xffe, 0x13, 12, 0x1000},      // 32 位指令的后半字缺页
	} {
		s.PC = tc.pc
		r.Write(r.Base+0x3000+tc.pc, 4, tc.ins)
		if _, err := s.Step(); err != nil || s.PC != 0 || s.Priv != ModeS ||
			s.CSR[sepc] != tc.pc || s.CSR[scause] != tc.cause || s.CSR[stval] != tc.val {
			t.Fatalf("指令 %#x，异常入口 %#x，scause=%d stval=%#x %v", tc.ins, s.PC, s.CSR[scause], s.CSR[stval], err)
		}
		if _, err := s.Step(); err != nil || s.X[5] != uint64(i+1) {
			t.Fatal("未执行零地址的异常处理程序", err)
		}
	}
}

func TestTrapReturn(t *testing.T) {
	c, r := setup()
	c.CSR[mstatus] |= mIE | sIE
	c.CSR[mtvec] = r.Base + 64
	c.CSR[medeleg] = 1 << 8
	c.CSR[stvec] = r.Base + 128
	runWord(t, c, r, 0x73) // ECALL 来自 M，不能向下委托
	if c.CSR[mcycle] != 1 || c.CSR[minstret] != 0 {
		t.Fatal("进入异常应消耗一个周期，ECALL 不计入完成指令数")
	}
	if c.CSR[mepc] != r.Base || c.PC != r.Base+64 || c.CSR[mcause] != 11 || c.CSR[mstatus]&mIE != 0 {
		t.Fatal("M 陷阱入口错误")
	}
	c.CSR[mepc] = r.Base + 4
	c.CSR[mstatus] = c.CSR[mstatus]&^mpp | 1<<11
	runWord(t, c, r, 0x30200073)
	if c.Priv != ModeS || c.PC != r.Base+4 || c.CSR[mstatus]&mIE == 0 {
		t.Fatal("MRET 错误")
	}
	c.CSR[sepc] = r.Base + 8
	c.CSR[mstatus] |= sPIE
	runWord(t, c, r, 0x10200073)
	if c.Priv != ModeU || c.PC != r.Base+8 {
		t.Fatal("SRET 未进入 U 模式")
	}
	runWord(t, c, r, 0x73)
	if c.Priv != ModeS || c.PC != r.Base+128 || c.CSR[sepc] != r.Base+8 || c.CSR[scause] != 8 || c.CSR[mstatus]&sIE != 0 {
		t.Fatal("U 模式 ECALL 未正确委托")
	}
	c.CSR[sepc] += 4
	runWord(t, c, r, 0x10200073)
	if c.Priv != ModeU || c.PC != r.Base+12 || c.CSR[mstatus]&sIE == 0 {
		t.Fatal("未正确返回用户态")
	}
}

func TestCSR(t *testing.T) {
	c, r := setup()
	c.X[1] = 3
	for j, tc := range []struct{ code, old, want uint64 }{
		{0x340091f3, 0, 3}, {0x3402e1f3, 3, 7}, {0x3400b1f3, 7, 4},
		{0x3402d1f3, 4, 5}, {0x3400a1f3, 5, 7}, {0x3402f1f3, 7, 2},
	} {
		runWord(t, c, r, tc.code)
		if c.X[3] != tc.old || c.CSR[mscratch] != tc.want {
			t.Fatalf("CSR 第 %d 步读写错误", j)
		}
	}
	c.writeCSR(sstatus, sIE|fs)
	status, _ := c.readCSR(mstatus)
	if status&sIE == 0 || status>>63 != 1 {
		t.Fatal("sstatus 与 mstatus 未共享")
	}
	c.writeCSR(frm, 3)
	c.writeCSR(fflags, 8)
	if c.CSR[fcsr] != 104 {
		t.Fatal("浮点 CSR 未共享")
	}
}

func TestIllegalAccess(t *testing.T) {
	for _, tc := range []struct {
		code   uint64
		mode   Privilege
		status uint64
	}{
		{0xf14091f3, ModeM, 0}, // 写只读 CSR
		{0x340021f3, ModeU, 0}, // 越权读
		{0x777021f3, ModeM, 0}, // 未实现的 CSR
		{0x30200073, ModeS, 0}, {0x10200073, ModeS, tsr}, {0x10500073, ModeS, tw},
		{0x12000073, ModeS, tvm}, {0x180021f3, ModeS, tvm},
		{0x0020f1d3, ModeM, 0},  // FS 关闭
		{0x002051d3, ModeM, fs}, // 非法舍入模式
	} {
		c, r := setup()
		c.Priv = tc.mode
		c.CSR[mstatus] = tc.status
		if err := r.Write(c.PC, 4, tc.code); err != nil {
			t.Fatal(err)
		}
		pc := c.PC
		_, err := c.Step()
		if ex, ok := err.(*Exception); !ok || ex.Code != 2 || c.PC != pc || c.Priv != tc.mode {
			t.Fatalf("%#x 应报告非法指令，实际 %v", tc.code, err)
		}
	}
}

func TestCounterWrites(t *testing.T) {
	c, r := setup()
	c.X[1] = 42
	runWord(t, c, r, 0xb0209073) // csrrw x0, minstret, x1
	runWord(t, c, r, 0xc02021f3) // csrrs x3, instret, x0
	if c.X[3] != 42 || c.CSR[minstret] != 43 {
		t.Fatal("显式写入的计数值不应额外加一")
	}
	runWord(t, c, r, 0xb0009073) // csrrw x0, mcycle, x1
	c.CSR[mtvec], c.CSR[mcountinhibit] = r.Base+64, 1
	runWord(t, c, r, 0x73)
	if c.CSR[mcycle] != 42 || c.CSR[minstret] != 44 {
		t.Fatal("周期计数已暂停，陷阱入口仍应遵守 mcountinhibit")
	}
}

func TestUserCountersAndFences(t *testing.T) {
	c, r := setup()
	c.Priv = ModeU
	for _, addr := range []uint32{cycle, timeCSR, instret} {
		bit := uint64(1) << (addr - cycle)
		for _, mask := range []uint64{0, 1, 2, 3} {
			c.writeCSR(mcounteren, (mask&1)*bit)
			c.writeCSR(scounteren, (mask>>1)*bit)
			if _, ok := c.readCSR(addr); ok != (mask == 3) {
				t.Fatalf("U 模式访问计数器 %#x 权限错误", addr)
			}
		}
	}
	runWord(t, c, r, 0x8330000f) // FENCE.TSO
	c.Priv = ModeS
	runWord(t, c, r, 0x0000100f) // FENCE.I
	if status, _ := c.readCSR(sstatus); status>>32&3 != 2 {
		t.Fatal("UXLEN 应固定为 64")
	}
}

func TestInterruptPriority(t *testing.T) {
	c, r := setup()
	c.Priv = ModeS
	c.CSR[mtvec] = r.Base + 65 // 向量模式
	c.CSR[stvec] = r.Base + 128
	c.writeCSR(mie, 0xaaa)
	c.writeCSR(mideleg, ssip|stip|seip)
	c.SetSignals(true, true, true, true)
	if _, err := c.Step(); err != nil || c.Priv != ModeM || c.PC != r.Base+64+4*11 || c.CSR[mcause] != interruptBit|11 {
		t.Fatal("M 级外部中断没有优先处理", err)
	}
	if c.CSR[mcycle] != 1 || c.CSR[minstret] != 0 {
		t.Fatal("中断占一个周期，没有执行被打断的指令")
	}
	if c.interrupt(c.EnabledInterrupts()) != nil {
		t.Fatal("进入 M 模式后应关闭本级中断")
	}
	c.SetSignals(true, true, false, true)
	runWord(t, c, r, 0x30200073) // MRET
	if irq := c.interrupt(c.EnabledInterrupts()); irq == nil || irq.Code != interruptBit|3 {
		t.Fatal("软件中断应先于定时器")
	}
	c.SetSignals(false, false, false, true)
	if c.interrupt(c.EnabledInterrupts()) != nil {
		t.Fatal("SIE=0 应屏蔽本级中断")
	}
	c.Priv = ModeU
	if _, err := c.Step(); err != nil || c.Priv != ModeS || c.CSR[scause] != interruptBit|9 || c.CSR[sepc] != r.Base {
		t.Fatal("外部中断未从 U 陷入 S", err)
	}
}

func TestExternalLevelNotWrittenBack(t *testing.T) {
	c, r := setup()
	c.SetSignals(false, false, false, true)
	runWord(t, c, r, 0x344161f3) // csrrsi x3, mip, 2
	if c.X[3] != seip {
		t.Fatal("没有读到外设电平")
	}
	c.SetSignals(false, false, false, false)
	if c.pending() != ssip {
		t.Fatal("SEIP 电平被错误地写回 mip")
	}
}
