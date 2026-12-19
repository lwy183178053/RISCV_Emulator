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
	c.writeCSR(pmpcfg0, 0x8900) // TOR 锁住 [0x1000,0x2000)
	c.writeCSR(pmpaddr0, 0)
	c.writeCSR(pmpaddr0+1, 0)
	c.writeCSR(pmpcfg0, 0)
	if c.allowed(0x1000, 4, writePerm, ModeM) || !c.allowed(0x1000, 4, readPerm, ModeS) || c.allowed(0, 4, readPerm, ModeS) {
		t.Fatal("锁定的 TOR 配置或边界被改变")
	}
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

func TestSv39(t *testing.T) {
	s, r := paged(t)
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
	r.Write(r.Base+0x2000, 8, (r.Base>>2)|0xc19) // 用户态只执行页
	s.Priv = ModeU
	_, err := s.read(0, 1, readPerm)
	requireFault(t, err, 13, 0)
	s.CSR[mstatus] |= mxr
	if _, err = s.read(0, 1, readPerm); err != nil {
		t.Fatal(err)
	}
	s.Priv = ModeS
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
	r.Write(r.Base+0x4000, 8, r.Base>>2|0x0f)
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
		r.Write(r.Base+offset, 8, r.Base>>2|0x0f)
		sfenceVMA(s)
		if pa, err := s.resolve(0x12345, 1, readPerm); err != nil || pa != r.Base+0x12345 {
			t.Fatalf("大页 %#x %v", pa, err)
		}
		r.Write(r.Base+offset, 8, r.Base>>2|0x40f)
		sfenceVMA(s)
		_, err := s.resolve(0x12345, 1, readPerm)
		requireFault(t, err, 13, 0x12345)
	}
}
