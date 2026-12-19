package cpu

import "testing"

func TestTrapReturn(t *testing.T) {
	c, r := setup()
	c.CSR[mstatus] |= mIE | sIE
	c.CSR[mtvec] = r.Base + 64
	c.CSR[medeleg] = 1 << 8
	c.CSR[stvec] = r.Base + 128
	runWord(t, c, r, 0x73) // ECALL 来自 M，不能向下委托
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
	c.HartID = 8
	runWord(t, c, r, 0xf14021f3) // csrrs x3, mhartid, x0
	if c.X[3] != 8 {
		t.Fatal("没有读到真实的 hart 编号")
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
		before := *c
		_, err := c.Step(r)
		if ex, ok := err.(*Exception); !ok || ex.Code != 2 || *c != before {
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
}
