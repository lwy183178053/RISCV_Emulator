package cpu

import "testing"

func TestGuestTranslation(t *testing.T) {
	c, ram := setupRAM(16*pageSize, false)
	s := &c.scratch
	// GPA 的第 40 位为 1，必须使用 Sv39x4 根表的后半段。
	const gpa = 0x600 << 30
	const va = 0x48
	const leaf = pteV | pteA | pteD
	root := ram.Base + 0x3000
	write := func(addr, value uint64) {
		t.Helper()
		if err := ram.Write(addr, 8, value); err != nil {
			t.Fatal(err)
		}
	}
	super := ram.Base>>2 | leaf | pteR | pteW | pteX | pteU
	write(root, super)
	write(ram.Base+0x4000, (gpa+0x5000)>>2|pteV)
	write(ram.Base+0x5000, (gpa+0x6000)>>2|pteV)
	last := ram.Base + 0x6000
	target := uint64((gpa+0x7000)>>2) | leaf
	write(last, target|pteR|pteW)
	write(ram.Base+0x7000+va, 0xdeadbeef)
	c.writeCSR(hgatp, 8<<60|ram.Base>>12)
	c.writeCSR(vsatp, 8<<60|(gpa+0x4000)>>12)
	c.Priv = ModeS
	c.X[1] = va
	c.writeCSR(hstatus, spvp)
	runWord(t, c, 0x6810c173) // HLV.WU x2,(x1)
	if c.X[2] != 0xdeadbeef || c.Virtual || c.hlv {
		t.Fatal("HLV 应使用客机地址，返回后仍在 HS")
	}
	c.X[2] = 0x12345678
	runWord(t, c, 0x6e20c073) // HSV.D x2,(x1)
	c.setVirtual(true)
	if v, err := s.read(va, 8, readPerm); err != nil || v != c.X[2] {
		t.Fatalf("两阶段地址转换读回 %#x %v", v, err)
	}
	// HTVAL 报 GPA>>2，HTINST 区分显式访存和为访问页表而产生的隐式访存。
	check := func(code, addr, inst uint64, err error) {
		t.Helper()
		requireFault(t, err, code, va)
		e := err.(*Exception)
		if e.gpa != addr>>2 || e.inst != inst {
			t.Fatalf("htval=%#x htinst=%#x", e.gpa, e.inst)
		}
	}
	write(root, super&^pteW)
	c.flushTLB()
	check(23, gpa+0x7000+va, 0, s.store(va, 1, 0))
	c.CSR[menvcfg], c.CSR[henvcfg] = cbze, cbze
	s.i = 0x0040a00f // CBO.ZERO (x1) 也应保留块内偏移
	check(23, gpa+0x7000+va, 0, cacheBlock(s))
	c.HardwareAD = true
	write(last, target&^pteA|pteR)
	_, err := s.read(va, 4, readPerm)
	check(21, gpa+0x6000, 0x3020, err)
	write(root, super&^pteU)
	_, err = s.read(va, 4, executePerm)
	check(20, gpa+0x4000, 0x3000, err)

	c.setVirtual(false)
	write(root, super)
	write(last, target|pteX)
	runWord(t, c, 0x6830c173) // HLVX.WU 允许读取只执行页面。
	if c.X[2] != 0x12345678 {
		t.Fatal("HLVX 读取错误")
	}
	c.setVirtual(true)
	_, err = s.read(va, 4, readPerm)
	requireFault(t, err, 13, va)
	c.writeCSR(vsstatus, mxr)
	if _, err = s.read(va, 4, readPerm); err != nil {
		t.Fatal(err)
	}
	c.setVirtual(false)
	_, err = s.read(va, 4, readPerm)
	requireFault(t, err, 5, va)
}

func TestGuestControl(t *testing.T) {
	c, r := setupRAM(2*pageSize, false)
	c.writeCSR(medeleg, ^uint64(0))
	c.writeCSR(stvec, r.Base+0x100)
	c.writeCSR(mstatus, mpv|1<<11|fs|vs)
	c.writeCSR(mepc, r.Base+0x200)
	runWord(t, c, 0x30200073)
	if !c.Virtual || c.Priv != ModeS || c.floatEnabled() || c.vectorEnabled() {
		t.Fatal("MRET 未进入隔离的 VS 环境")
	}
	runWord(t, c, 0x10009073) // CSRW sstatus,x1
	c.X[1] = sIE | 1<<13 | 1<<9
	runWord(t, c, 0x10009073)
	c.dirtyFloat()
	c.dirtyVector()
	if c.CSR[vsstatus] != sIE|fs|vs || c.CSR[mstatus]&sIE != 0 {
		t.Fatal("VS 状态未与 HS 隔离")
	}
	pc := c.PC
	runWord(t, c, 0x73)
	if c.Virtual || c.CSR[scause] != 10 || c.CSR[sepc] != pc || c.CSR[hstatus]&(spv|spvp) != spv|spvp {
		t.Fatal("VS ECALL 未返回 HS")
	}
	c.writeCSR(sepc, pc+4)
	runWord(t, c, 0x10200073)
	if !c.Virtual || c.PC != pc+4 || c.CSR[hstatus]&spv != 0 {
		t.Fatal("SRET 未恢复 VS")
	}
	runWord(t, c, 0x600020f3) // 直接从 VS 读取 hstatus
	if c.CSR[scause] != 22 || c.CSR[stval] != 0x600020f3 {
		t.Fatal("VS 访问宿主 CSR 未触发虚拟指令异常")
	}
	c.writeCSR(hedeleg, 1<<13)
	c.setVirtual(true)
	c.takeTrap(&Exception{Code: 13, Value: 0x125})
	if !c.Virtual || c.PC != 0 || c.CSR[vstval] != 0x125 || c.CSR[vscause] != 13 {
		t.Fatal("VS 缺页异常必须允许零入口")
	}
}

func TestStateEnable(t *testing.T) {
	c, r := setup()
	c.Priv = ModeS
	c.setVirtual(true)
	read := func(addr uint32, cause uint64) {
		t.Helper()
		raw := uint64(addr)<<20 | 0x20f3 // csrr x1, addr
		r.Write(c.PC, 4, raw)
		_, err := c.Step()
		if cause != 0 {
			requireFault(t, err, cause, raw)
		} else if err != nil {
			t.Fatal(err)
		}
	}
	// M 没有开放状态时，HS 本身也没有权限模拟这次读。
	read(henvcfg, 2)
	read(senvcfg, 2)
	for n := range uint32(4) {
		read(hstateen+n, 2)
		c.writeCSR(mstateen+n, enableState|enableEnv)
		read(hstateen+n, 22)
		read(sstateen+n, 22)
		c.writeCSR(hstateen+n, enableState)
		read(sstateen+n, 0)
	}
	read(senvcfg, 22)
	c.writeCSR(hstateen, enableState|enableEnv)
	read(senvcfg, 0)
	c.Priv = ModeU
	read(senvcfg, 22)
	c.writeCSR(mstateen, 0)
	read(senvcfg, 2)
}

func TestGuestInterrupts(t *testing.T) {
	c, r := setup()
	c.Priv = ModeS
	c.writeCSR(hideleg, vsInterrupts)
	c.writeCSR(vsie, ssip|seip|stip)
	c.writeCSR(vstvec, r.Base+1)
	c.writeCSR(vsstatus, sIE)
	c.writeCSR(hvip, ssip<<1)
	if c.interrupt(c.EnabledInterrupts()) != nil {
		t.Fatal("委派的 VS 中断不能打断宿主")
	}
	c.setVirtual(true)
	if _, err := c.Step(); err != nil || c.PC != r.Base+4 || c.CSR[vscause] != interruptBit|1 {
		t.Fatal("VSSI 未转成 SSI 或向量地址错误", err)
	}
	c.writeCSR(vsip, 0)
	c.writeCSR(menvcfg, stce)
	c.writeCSR(henvcfg, stce)
	c.writeCSR(htimedelta, 7)
	c.writeCSR(vstimecmp, 20)
	c.SetSupervisorTime(12)
	if c.EnabledInterrupts() != 0 || c.UntilSupervisorTimer(12, 200) != 1 {
		t.Fatal("客机定时器提前触发")
	}
	c.SetSupervisorTime(13)
	if v, _ := c.readCSR(vsip); v != stip {
		t.Fatalf("vsip=%#x", v)
	}
	c.writeCSR(htimedelta, ^uint64(1)) // 相对宿主时钟慢两个 tick
	c.writeCSR(vstimecmp, 1)
	if c.UntilSupervisorTimer(0, 4) != 2 {
		t.Fatal("漏掉了客机时钟的回绕点")
	}
	c.SetSupervisorTime(2)
	if v, _ := c.readCSR(vsip); v != 0 || c.UntilSupervisorTimer(2, 4) != 1 {
		t.Fatal("回绕后应先撤销 VSTIP，再等待下一次到期")
	}
}
