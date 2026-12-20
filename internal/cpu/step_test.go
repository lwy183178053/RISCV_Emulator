package cpu

import (
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

type testBus struct{ *memory.RAM }

func (b testBus) Memory() *memory.RAM { return b.RAM }
func (testBus) Time() uint64          { return 0 }

func setup() (*CPU, *memory.RAM) {
	c := &CPU{}
	r := &memory.RAM{Base: 0x80000000, Data: make([]byte, 512)}
	c.Reset(r.Base, testBus{r})
	// 这些指令测试没有固件，代替 M 模式固件开放全部地址供 S/U 访问。
	c.writeCSR(pmpaddr0, ^uint64(0))
	c.writeCSR(pmpcfg0, 0x1f)
	return c, r
}

func runWord(t *testing.T, c *CPU, r *memory.RAM, code uint64) {
	t.Helper()
	if err := r.Write(c.PC, 4, code); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Step(); err != nil {
		t.Fatalf("%#x: %v", code, err)
	}
}

func TestFetch(t *testing.T) {
	c, r := setup()
	runWord(t, c, r, 0xfff00013) // addi x0, x0, -1
	if c.X[0] != 0 {
		t.Fatal("x0 不允许写入")
	}
	c.X[1] = c.PC + 13
	runWord(t, c, r, 0x9082) // C.JALR 的返回地址只加 2
	if c.PC != r.Base+16 || c.X[1] != r.Base+6 {
		t.Fatal("压缩跳转地址错误")
	}
	c.PC = r.Base + 1
	_, err := c.Step()
	requireFault(t, err, 0, c.PC)
	c.PC = r.Base + uint64(len(r.Data)) - 2
	r.Write(c.PC, 2, 0x13)
	_, err = c.Step()
	requireFault(t, err, 1, c.PC+2)
}

func TestInstructionPage(t *testing.T) {
	c, ram := setup()
	ram.Data = make([]byte, pageSize)
	c.Priv = ModeS
	// 同一地址先后写入 ADDI、C.NOP，不能沿用旧译码和旧指令长度。
	runWord(t, c, ram, 0x00100093)
	c.PC = ram.Base
	runWord(t, c, ram, 0x00200093)
	c.PC = ram.Base
	runWord(t, c, ram, 1)
	if c.X[1] != 2 || c.PC != ram.Base+2 {
		t.Fatal("代码改写后应重新译码")
	}
	// 非法压缩指令后面还有一个半字，不能一起写进 tval。
	ram.Write(c.PC, 4, 0x12340000)
	_, err := c.Step()
	requireFault(t, err, 2, 0)
	c.writeCSR(pmpcfg0, 0x1b) // 去掉执行权限，原来的可执行页必须失效。
	_, err = c.Step()
	requireFault(t, err, 1, c.PC)
}

func TestWordAndMultiply(t *testing.T) {
	all := ^uint64(0)
	if addw(0x7fffffff, 1) != 0xffffffff80000000 || sraw(0x80000000, 63) != all || srlw(all, 32) != all {
		t.Fatal("W 类符号扩展或移位量错误")
	}
	if mulh(all, 2) != all || mulhu(all, 2) != 1 || mulhsu(all, all) != all {
		t.Fatal("高半乘积错误")
	}
	if div(7, 0) != all || rem(7, 0) != 7 || div(1<<63, all) != 1<<63 || rem(1<<63, all) != 0 {
		t.Fatal("除法边界错误")
	}
	if divuw(1, 0) != all || remuw(0x80000000, 0) != 0xffffffff80000000 {
		t.Fatal("无符号 W 类除零错误")
	}
}

func TestAtomic(t *testing.T) {
	c, r := setup()
	c.X[1], c.X[2] = r.Base+128, 4
	// 在 LR 前一次性装入指令，避免装载代码本身使保留失效。
	const lrW, scW, addW = 0x1000a1af, 0x1820a1af, 0x0620a1af
	for i, code := range []uint64{lrW, scW, scW, lrW, scW, addW} {
		r.Write(c.PC+uint64(4*i), 4, code)
	}
	for i, want := range []uint64{0, 0, 1, 4, 1, 9} {
		if i == 4 {
			r.Write(c.X[1], 4, 9) // 模拟 LR 和 SC 之间发生一次外部写入
		}
		if _, err := c.Step(); err != nil || c.X[3] != want {
			t.Fatalf("第 %d 步，x3=%x，%v", i, c.X[3], err)
		}
	}
	if v, _ := r.Read(c.X[1], 4); v != 13 {
		t.Fatal("AMOADD.W 写回错误", v)
	}
}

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
