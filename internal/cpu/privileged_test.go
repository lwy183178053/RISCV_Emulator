package cpu

import (
	"sync/atomic"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

func requireFault(t *testing.T, err error, code, addr uint64) {
	t.Helper()
	e, ok := err.(*Exception)
	if !ok || e.Code != code || e.Value != addr {
		t.Fatalf("期望 cause=%d tval=%#x，实际 %v", code, addr, err)
	}
}

func TestPMP(t *testing.T) {
	var c CPU
	if c.allowed(0x1000, 4, readPerm, ModeS) || !c.allowed(0x1000, 4, readPerm, ModeM) {
		t.Fatal("未匹配 PMP 时的权限错误")
	}
	// 0 号 NA4 只读，1 号 NAPOT 允许整段 4 KiB 的读写和执行。
	c.writeCSR(pmpaddr0, 0x1000>>2)
	c.writeCSR(pmpaddr0+1, 0x1000>>2|0x1ff)
	c.writeCSR(pmpcfg0, 0x1f11)
	if !c.allowed(0x1000, 4, readPerm, ModeU) || c.allowed(0x1000, 4, writePerm, ModeU) ||
		c.allowed(0x1000, 8, readPerm, ModeS) || !c.allowed(0x1ffc, 4, writePerm, ModeS) ||
		c.allowed(0x2000, 1, readPerm, ModeS) {
		t.Fatal("PMP 区间或优先级错误")
	}

	c.writeCSR(pmpaddr0+1, 0x2000>>2)
	c.writeCSR(pmpcfg0, 0x0900)
	c.writeCSR(pmpaddr0, 0x1800>>2)
	if c.allowed(0x1000, 4, readPerm, ModeS) || !c.allowed(0x1800, 4, readPerm, ModeS) {
		t.Fatal("改写前一个地址后，下一条 TOR 区间的下界也应更新")
	}
	c.writeCSR(pmpaddr0, 0x1000>>2)
	c.writeCSR(pmpcfg0, 0x8900) // TOR 锁住 [0x1000,0x2000)
	c.writeCSR(pmpaddr0, 0)
	c.writeCSR(pmpaddr0+1, 0)
	c.writeCSR(pmpcfg0, 0)
	if c.allowed(0x1000, 4, writePerm, ModeM) || !c.allowed(0x1000, 4, readPerm, ModeS) || c.allowed(0, 4, readPerm, ModeS) {
		t.Fatal("锁定的 TOR 配置或边界被改变")
	}
}

func TestCachedRAMBounds(t *testing.T) {
	c, r := setup()
	s := &c.scratch
	c.Priv = ModeS
	// RAM 不足一页，缓存了地址转换后仍要拒绝超出 RAM 的读写。
	end := r.Base + uint64(len(r.Data))
	if err := s.store(end-4, 4, 7); err != nil {
		t.Fatal(err)
	}
	if v, err := s.read(end-4, 4, readPerm); err != nil || v != 7 {
		t.Fatalf("末尾读取错误 %d %v", v, err)
	}
	requireFault(t, s.store(end, 4, 0), 7, end)
	_, err := s.read(end, 4, readPerm)
	requireFault(t, err, 5, end)
	s.X[1], s.i = end, 1<<15 // rs1=x1，偏移为零
	requireFault(t, s.load(4, true), 5, end)
	requireFault(t, load64(s), 5, end)
}

// 物理页 0/1/2 放三级页表，虚拟页 0 和 1 指向不连续的物理页 3 和 5。
func paged(t *testing.T) (*step, *memory.RAM) {
	t.Helper()
	c, r := setupRAM(6*pageSize, false)
	for i, pte := range map[uint64]uint64{0: 0x401, 0x1000: 0x801, 0x2000: 0xc0f, 0x2008: 0x1407} {
		if err := r.Write(r.Base+i, 8, (r.Base>>2)|pte); err != nil {
			t.Fatal(err)
		}
	}
	c.Priv = ModeS
	c.writeCSR(satp, 8<<60|r.Base>>12)
	return &c.scratch, r
}

func TestNapOTAndMemoryType(t *testing.T) {
	c, r := setupRAM(32*pageSize, false)
	s := &c.scratch
	s.Priv = ModeS
	r.Write(r.Base, 8, r.Base>>2|0x401)
	r.Write(r.Base+0x1000, 8, r.Base>>2|0x801)
	s.writeCSR(satp, 8<<60|r.Base>>12)
	// 16 个 VPN 共用同一种 NAPOT 编码，页号低四位必须来自虚拟地址。
	leaf := r.Base>>2 | 0x18000>>2 | pteV | pteR | pteA | 1<<63
	for i := uint64(0); i < 16; i++ {
		r.Write(r.Base+0x2000+i*8, 8, leaf)
		addr := i*pageSize + 20
		if pa, err := s.resolve(addr, 4, readPerm); err != nil || pa != r.Base+0x10000+addr {
			t.Fatalf("NAPOT %#x → %#x %v", addr, pa, err)
		}
	}
	for _, tc := range []struct {
		cfg, pte uint64
		valid    bool
	}{
		{0, leaf | 1<<61, false}, {pbmte, leaf | 1<<61, true},
		{pbmte, leaf | 2<<61, true}, {pbmte, leaf | 3<<61, false},
		{pbmte, leaf | 1<<10, false},
	} {
		r.Write(r.Base+0x2000, 8, tc.pte)
		s.writeCSR(menvcfg, tc.cfg)
		_, err := s.resolve(0, 4, readPerm)
		if (err == nil) != tc.valid {
			t.Fatalf("PBMTE=%#x PTE=%#x %v", tc.cfg, tc.pte, err)
		}
	}
}

func TestTaggedCacheBlock(t *testing.T) {
	s, r := paged(t)
	s.writeCSR(menvcfg, 2<<32|cbze|cbcfe)
	s.X[1] = 0xc00000000000005c
	s.i = 1<<15 | 4<<20 // cbo.zero (x1)
	requireFault(t, cacheBlock(s), 15, 0x5c)
	pte := r.Base>>2 | 0xc0f | pteA
	r.Write(r.Base+0x2000, 8, pte)
	requireFault(t, cacheBlock(s), 15, 0x5c) // D 仍为零
	s.i = 1<<15 | 1<<20
	if err := cacheBlock(s); err != nil {
		t.Fatal("CBO.CLEAN 不应要求 D 位", err)
	}
	s.i = 1<<15 | 4<<20
	r.Write(r.Base+0x2000, 8, pte|pteD)
	line, _ := r.Range(r.Base+0x303f, 66)
	for i := range line {
		line[i] = 1
	}
	if err := cacheBlock(s); err != nil {
		t.Fatal(err)
	}
	for i, b := range line {
		if (b == 1) != (i == 0 || i == 65) {
			t.Fatalf("清零越界或不完整，偏移 %d", i)
		}
	}
	s.CSR[mstatus] |= mxr
	requireFault(t, cacheBlock(s), 15, s.X[1])
}

func TestSvade(t *testing.T) {
	s, r := paged(t)
	addr, pte := uint64(0x48), r.Base+0x2000
	leaf, _ := r.Read(pte, 8)
	s.PC = addr
	_, err := s.Step()
	requireFault(t, err, 12, addr)
	_, err = s.read(addr, 4, readPerm)
	requireFault(t, err, 13, addr)
	requireFault(t, s.store(addr, 4, 1), 15, addr)
	if v, _ := r.Read(pte, 8); v != leaf {
		t.Fatal("Svade 缺页时不能修改页表项")
	}

	// 内核只补 A 后，读命中 TLB 也不能让后面的写绕过 D 检查。
	r.Write(pte, 8, leaf|pteA)
	sfenceVMA(s)
	if _, err := s.read(addr, 4, readPerm); err != nil {
		t.Fatal(err)
	}
	requireFault(t, s.store(addr, 4, 1), 15, addr)
	if v, _ := r.Read(r.Base+0x3000+addr, 4); v != 0 {
		t.Fatal("D 缺页时写入了数据")
	}
	r.Write(pte, 8, leaf|pteA|pteD)
	sfenceVMA(s)
	if err := s.store(addr, 4, 1); err != nil {
		t.Fatal(err)
	}
}

func TestSv39(t *testing.T) {
	s, r := paged(t)
	s.HardwareAD = true
	const addr = 0xffc
	const value = 0x1122334455667788
	if err := s.store(addr, 8, value); err != nil {
		t.Fatal(err)
	}
	lo, _ := r.Read(r.Base+0x3ffc, 4)
	hi, _ := r.Read(r.Base+0x5000, 4)
	got, err := s.read(addr, 8, readPerm)
	if err != nil || got != value || lo != 0x55667788 || hi != 0x11223344 {
		t.Fatalf("跨页读写错误 %#x %v", got, err)
	}
	for _, offset := range []uint64{0x2000, 0x2008} {
		pte, _ := r.Read(r.Base+offset, 8)
		if pte&(pteA|pteD) != pteA|pteD {
			t.Fatal("未更新 A/D 位")
		}
	}
	// 第二页变只读，SFENCE.VMA 后拒绝写入，同时第一页保持原样。
	r.Write(r.Base+0x2008, 8, (r.Base>>2)|0x1403)
	if err := sfenceVMA(s); err != nil {
		t.Fatal(err)
	}
	requireFault(t, s.store(addr, 8, 0), 15, 0x1000)
	if v, _ := r.Read(r.Base+0x3ffc, 4); v != lo {
		t.Fatal("跨页错误导致部分写入")
	}

	r.Write(r.Base+0x3ffe, 2, 0x0013) // ADDI 的低半字
	s.PC = 0xffe
	_, err = s.Step() // 低半字的最低两位为 11，后一页不可执行
	requireFault(t, err, 12, 0x1000)
	if s.PC != 0xffe {
		t.Fatal("跨页取指异常应保留原始 PC")
	}
	_, err = s.read(1<<38, 1, readPerm)
	requireFault(t, err, 13, 1<<38)
}

func TestSv39PrivilegeAndSwitch(t *testing.T) {
	s, r := paged(t)
	// 在 U/S/M 间切换后，同一地址必须重新核对当前权限。
	checkRead := func(allowed bool) {
		t.Helper()
		_, err := s.read(0, 1, readPerm)
		if !allowed {
			requireFault(t, err, 13, 0)
		} else if err != nil {
			t.Fatal(err)
		}
	}
	r.Write(r.Base+0x2000, 8, (r.Base>>2)|0xc19|pteA) // 用户态只执行页
	s.Priv = ModeU
	// 在虚拟地址 0 缓存取指页，切回 S 模式后必须重新检查同一页的执行权限。
	r.Write(r.Base+0x3000, 4, 0x00010001) // 两条 C.NOP
	s.PC = 0
	if _, err := s.Step(); err != nil || s.PC != 2 {
		t.Fatalf("用户页取指失败，PC=%#x err=%v", s.PC, err)
	}
	checkRead(false)
	s.CSR[mstatus] |= mxr
	checkRead(true)
	s.Priv = ModeS
	_, err := s.Step()
	requireFault(t, err, 12, 2)
	checkRead(false)
	s.CSR[mstatus] |= sum
	checkRead(true)
	_, err = s.read(0, 2, executePerm)
	requireFault(t, err, 12, 0)
	s.Priv = ModeM
	if pa, err := s.resolve(0, 1, readPerm); err != nil || pa != 0 {
		t.Fatal("SUM 置位时 M 模式不能复用 S 模式的地址映射")
	}
	s.CSR[mstatus] |= mprv | 1<<11
	if pa, err := s.resolve(0, 1, readPerm); err != nil || pa != r.Base+0x3000 {
		t.Fatal("MPRV 数据访问未使用 MPP")
	}
	if pa, err := s.resolve(0, 2, executePerm); err != nil || pa != 0 {
		t.Fatal("MPRV 不应影响取指")
	}

	// 第二张根页表用 1 GiB 叶子映射同一虚拟地址。
	r.Write(r.Base+0x4000, 8, r.Base>>2|0x0f|pteA)
	s.writeCSR(satp, 8<<60|(r.Base+0x4000)>>12)
	if pa, err := s.resolve(0, 1, readPerm); err != nil || pa != r.Base {
		t.Fatal("切换 satp 后沿用了旧映射")
	}
	old := s.CSR[satp]
	s.writeCSR(satp, 9<<60)
	if s.CSR[satp] != old {
		t.Fatal("未实现的 Sv48 写入必须忽略")
	}
}

func TestSv39Superpages(t *testing.T) {
	s, r := paged(t)
	for _, offset := range []uint64{0x1000, 0} {
		r.Write(r.Base+offset, 8, r.Base>>2|0x0f|pteA)
		sfenceVMA(s)
		if pa, err := s.resolve(0x12345, 1, readPerm); err != nil || pa != r.Base+0x12345 {
			t.Fatalf("大页 %#x %v", pa, err)
		}
		r.Write(r.Base+offset, 8, r.Base>>2|0x40f|pteA)
		sfenceVMA(s)
		_, err := s.resolve(0x12345, 1, readPerm)
		requireFault(t, err, 13, 0x12345)
	}
}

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
	runWord(t, c, 0x73) // ECALL 来自 M，不能向下委托
	if c.CSR[mcycle] != 1 || c.CSR[minstret] != 0 {
		t.Fatal("进入异常应消耗一个周期，ECALL 不计入完成指令数")
	}
	if c.CSR[mepc] != r.Base || c.PC != r.Base+64 || c.CSR[mcause] != 11 || c.CSR[mstatus]&mIE != 0 {
		t.Fatal("M 陷阱入口错误")
	}
	c.CSR[mepc] = r.Base + 4
	c.CSR[mstatus] = c.CSR[mstatus]&^mpp | 1<<11
	runWord(t, c, 0x30200073)
	if c.Priv != ModeS || c.PC != r.Base+4 || c.CSR[mstatus]&mIE == 0 {
		t.Fatal("MRET 错误")
	}
	c.CSR[sepc] = r.Base + 8
	c.CSR[mstatus] |= sPIE
	runWord(t, c, 0x10200073)
	if c.Priv != ModeU || c.PC != r.Base+8 {
		t.Fatal("SRET 未进入 U 模式")
	}
	runWord(t, c, 0x73)
	if c.Priv != ModeS || c.PC != r.Base+128 || c.CSR[sepc] != r.Base+8 || c.CSR[scause] != 8 || c.CSR[mstatus]&sIE != 0 {
		t.Fatal("U 模式 ECALL 未正确委托")
	}
	c.CSR[sepc] += 4
	runWord(t, c, 0x10200073)
	if c.Priv != ModeU || c.PC != r.Base+12 || c.CSR[mstatus]&sIE == 0 {
		t.Fatal("未正确返回用户态")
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
	runWord(t, c, 0x30200073) // MRET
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
	c, _ := setup()
	c.writeCSR(hvip, ssip<<1)
	c.SetSignals(false, false, false, true)
	runWord(t, c, 0x344161f3) // csrrsi x3, mip, 2
	if c.X[3] != seip|ssip<<1 {
		t.Fatal("没有读到外设电平和虚拟软件中断")
	}
	c.SetSignals(false, false, false, false)
	if c.pending() != ssip|ssip<<1 {
		t.Fatal("读改写 mip 应保留 hvip.VSSIP，且不能写回 SEIP 电平")
	}
	runWord(t, c, 0x34427073) // csrrci x0, mip, 4
	if c.pending() != ssip {
		t.Fatal("清除 mip.VSSIP 应同步清除 hvip.VSSIP")
	}
}

func TestBreakpoints(t *testing.T) {
	c, r := setupRAM(2*pageSize, false)
	base := r.Base
	c.X[2] = base + pageSize
	c.CSR[mstatus] |= mIE
	r.Write(base, 8, 0xe41ae016e80e) // C.SDSP，第三条写 sp+8
	c.writeCSR(tdata1, 2<<60|1<<6|executePerm)
	c.writeCSR(tdata2, base+4)
	c.writeCSR(tselect, 1)
	c.writeCSR(tdata1, 6<<60|1<<6|writePerm)
	c.writeCSR(tdata2, c.X[2]+8)
	c.X[6] = 42
	var n uint64
	_, err := c.RunUntil(&n, 3, new(atomic.Uint64), 0)
	requireFault(t, err, 3, base+4)
	c.writeCSR(tselect, 0)
	c.writeCSR(tdata1, 0)
	_, err = c.Step()
	requireFault(t, err, 3, c.X[2]+8)
	if v, _ := r.Read(c.X[2]+8, 8); v != 0 || n != 2 {
		t.Fatal("写断点必须在提交写入之前触发")
	}
	c.CSR[mstatus] &^= mIE
	if _, err = c.Step(); err != nil {
		t.Fatal("陷阱处理期间不能再次触发", err)
	}
	c.writeCSR(tselect, 1)
	c.writeCSR(tdata1, 2<<60|1<<6|readPerm)
	c.CSR[mstatus] |= mIE
	r.Write(c.PC, 4, 0x00813503) // LD a0,8(sp)
	_, err = c.Step()
	requireFault(t, err, 3, c.X[2]+8)

	c.Priv = ModeS
	c.setVirtual(true)
	c.writeCSR(tdata1, 6<<60|1<<4|readPerm)
	if c.breakpoint(c.X[2]+8, readPerm) {
		t.Fatal("HS 断点不应在 VS 模式触发")
	}
	c.writeCSR(tdata1, 6<<60|1<<24|readPerm)
	if !c.breakpoint(c.X[2]+8, readPerm) {
		t.Fatal("VS 模式未触发自己的断点")
	}
	c.CSR[medeleg], c.CSR[hedeleg] = 8, 8
	if c.breakpoint(c.X[2]+8, readPerm) {
		t.Fatal("VS 陷阱处理期间不应再次触发")
	}
}
