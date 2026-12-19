package cpu

import "testing"

func TestBoxing(t *testing.T) {
	c, r := setup()
	c.X[1] = 0x3f800000
	runWord(t, c, r, 0xf00081d3) // fmv.w.x f3, x1
	if c.F[3] != 0xffffffff3f800000 {
		t.Fatalf("单精度装箱错误 %x", c.F[3])
	}
	c.F[1], c.F[2] = c.F[3], 0x3f800000 // f2 高 32 位无效
	runWord(t, c, r, 0x0020f1d3)        // fadd.s
	if c.F[3] != 0xffffffff7fc00000 {
		t.Fatalf("装箱无效时应返回标准 NaN，实际 %x", c.F[3])
	}
	c.F[1] = 0x80000000
	runWord(t, c, r, 0xe00081d3) // fmv.x.w 绕过装箱检查
	if c.X[3] != 0xffffffff80000000 {
		t.Fatalf("按位搬运错误 %x", c.X[3])
	}
}

func TestDynamicRounding(t *testing.T) {
	c, r := setup()
	c.writeCSR(frm, 3)                                      // 向正无穷
	c.F[1], c.F[2] = 0xffffffff3f800000, 0xffffffff33800000 // 1 + 2^-24
	runWord(t, c, r, 0x0020f1d3)
	if c.F[3] != 0xffffffff3f800001 || c.CSR[fcsr]&31 != 1 {
		t.Fatal("动态舍入或 NX 错误")
	}
	c.F[2] = 0xffffffff00000000
	runWord(t, c, r, 0x1820f1d3) // 1 / 0
	if c.F[3] != 0xffffffff7f800000 || c.CSR[fcsr]&31 != 9 {
		t.Fatal("DZ 与 NX 未累积")
	}
}
