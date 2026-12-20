package cpu

import (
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
	c, r := setup()
	r.Data = make([]byte, 6*pageSize)
	for i, pte := range map[uint64]uint64{0: 0x401, 0x1000: 0x801, 0x2000: 0xc0f, 0x2008: 0x1407} {
		if err := r.Write(r.Base+i, 8, (r.Base>>2)|pte); err != nil {
			t.Fatal(err)
		}
	}
	c.Priv = ModeS
	c.writeCSR(satp, 8<<60|r.Base>>12)
	return &c.scratch, r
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
	r.Write(r.Base+0x2000, 8, (r.Base>>2)|0xc19|pteA) // 用户态只执行页
	s.Priv = ModeU
	// 在虚拟地址 0 缓存取指页，切回 S 模式后必须重新检查同一页的执行权限。
	r.Write(r.Base+0x3000, 4, 0x00010001) // 两条 C.NOP
	s.PC = 0
	if _, err := s.Step(); err != nil || s.PC != 2 {
		t.Fatalf("用户页取指失败，PC=%#x err=%v", s.PC, err)
	}
	_, err := s.read(0, 1, readPerm)
	requireFault(t, err, 13, 0)
	s.CSR[mstatus] |= mxr
	if _, err = s.read(0, 1, readPerm); err != nil {
		t.Fatal(err)
	}
	s.Priv = ModeS
	_, err = s.Step()
	requireFault(t, err, 12, 2)
	_, err = s.read(0, 1, readPerm)
	requireFault(t, err, 13, 0)
	s.CSR[mstatus] |= sum
	if _, err = s.read(0, 1, readPerm); err != nil {
		t.Fatal(err)
	}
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
