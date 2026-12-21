package cpu

import (
	"sync/atomic"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

type testBus struct{ *memory.RAM }

func (b testBus) Memory() *memory.RAM { return b.RAM }
func (testBus) Time() uint64          { return 0 }

func setup() (*CPU, *memory.RAM) { return setupRAM(512, false) }

func setupRAM(size int, shared bool) (*CPU, *memory.RAM) {
	c := new(CPU)
	r := memory.New(0x80000000, size, shared)
	c.Reset(r.Base, testBus{&r})
	// 这些指令测试没有固件，代替 M 模式固件开放全部地址供 S/U 访问。
	c.writeCSR(pmpaddr0, ^uint64(0))
	c.writeCSR(pmpcfg0, 0x1f)
	return c, &r
}

func TestStackSequence(t *testing.T) {
	for _, shared := range []bool{false, true} {
		c, r := setupRAM(2*pageSize, shared)
		var steps uint64
		var changes atomic.Uint64

		// 前两条 C.LDSP 读栈页的最后 8 字节，第三条越界。
		end := r.Base + uint64(len(r.Data))
		c.X[2] = end - 8
		r.Write(end-8, 8, 42)
		r.Write(c.PC, 8, 0x622261826082)
		_, err := c.RunUntil(&steps, 3, &changes, 0)
		requireFault(t, err, 5, end)
		if steps != 2 || c.PC != r.Base+4 || c.X[1] != 42 || c.X[3] != 42 {
			t.Fatal("跨页时必须保留已经完成的两次读取，异常 PC 指向第三条")
		}

		// 栈和代码在同一页。第二条 C.SDSP 把第三条改成 C.ADDI x1, 1。
		c.PC, c.X[2], c.X[5] = r.Base+4, r.Base+8, 0x0085
		r.Write(c.PC, 8, 0xe41ae016e80e)
		if _, err := c.RunUntil(&steps, 5, &changes, 0); err != nil || c.X[1] != 43 {
			t.Fatal("必须执行栈写入后的新指令", err)
		}
	}
}

func TestSharedStack(t *testing.T) {
	c, r := setupRAM(2*pageSize, true)
	sp := r.Base + pageSize
	c.X[2], c.X[1], c.X[8], c.X[9], c.X[18] = sp, 1, 8, 9, 18
	r.Write(c.PC, 8, 0xec4ae826e422e006) // 连续四条 C.SDSP
	old, _ := r.Code(sp, new(memory.CodeCache))
	r.LoadReserved(1, sp+16, 8)
	r.LoadReserved(2, sp+64, 8)

	var steps uint64
	_, err := c.RunUntil(&steps, 3, new(atomic.Uint64), 0)
	if err != nil || steps != 3 || c.PC != r.Base+6 || c.CSR[minstret] != 3 {
		t.Fatalf("栈写入超出执行预算，steps=%d PC=%#x err=%v", steps, c.PC, err)
	}
	for i, want := range []uint64{1, 8, 9, 0} {
		if v, _ := r.Read(sp+uint64(i)*8, 8); v != want {
			t.Fatalf("栈槽 %d 得到 %d，期望 %d", i, v, want)
		}
	}
	if !old.Changed(r) || r.StoreConditional(1, sp+16, 8, 0) || !r.StoreConditional(2, sp+64, 8, 1) {
		t.Fatal("连续写入必须使取指副本和重叠的 LR 失效")
	}
}

func runWord(t *testing.T, c *CPU, code uint64) {
	t.Helper()
	if err := c.scratch.ram.Write(c.PC, 4, code); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Step(); err != nil {
		t.Fatalf("%#x: %v", code, err)
	}
}

func TestFetch(t *testing.T) {
	c, r := setup()
	runWord(t, c, 0xfff00013) // addi x0, x0, -1
	if c.X[0] != 0 {
		t.Fatal("x0 不允许写入")
	}
	c.X[1] = c.PC + 13
	runWord(t, c, 0x9082) // C.JALR 的返回地址只加 2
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
	c, ram := setupRAM(pageSize, false)
	c.Priv = ModeS
	// 同一地址先后写入 ADDI、C.NOP，不能沿用旧译码和旧指令长度。
	runWord(t, c, 0x00100093)
	c.PC = ram.Base
	runWord(t, c, 0x00200093)
	c.PC = ram.Base
	runWord(t, c, 1)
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

// 另一个 hart 反复替换一条对齐指令，读到两次写入拼接出的编码就会得到错误的寄存器值。
func TestAtomicInstructionFetch(t *testing.T) {
	for _, tc := range []struct {
		size int
		a, b uint64
	}{
		{2, 0x4085, 0x4109},         // c.li x1,1 和 c.li x2,2
		{4, 0x00100093, 0x00200113}, // addi x1,x0,1 和 addi x2,x0,2
	} {
		for _, partial := range []bool{false, true} {
			c, r := setupRAM(pageSize, true)
			c.Priv = ModeS
			if partial {
				c.writeCSR(pmpaddr0, r.Base>>2)
				c.writeCSR(pmpcfg0, 0x15) // NA4 只允许前 4 字节读和执行，不能复制整页。
			}
			r.WriteMapped(r.Base, tc.size, tc.a)
			done := make(chan struct{})
			go func() {
				for range 2000 {
					r.WriteMapped(r.Base, tc.size, tc.b)
					r.WriteMapped(r.Base, tc.size, tc.a)
				}
				close(done)
			}()
			for range 2000 {
				c.PC, c.X[1], c.X[2] = r.Base, 0, 0
				_, err := c.Step()
				if err != nil || !(c.X[1] == 1 && c.X[2] == 0 || c.X[1] == 0 && c.X[2] == 2) {
					t.Errorf("宽度 %d，局部 PMP=%v，x1=%d x2=%d %v", tc.size, partial, c.X[1], c.X[2], err)
					break
				}
			}
			<-done
		}
	}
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
	const lrW, scW, addW = 0x1000a1af, 0x1820a1af, 0x0620a1af
	for i, tc := range []struct{ code, want uint64 }{
		{lrW, 0}, {scW, 0}, {scW, 1}, {lrW, 4}, {scW, 1}, {addW, 9},
	} {
		if i == 4 {
			r.Write(c.X[1], 4, 9) // 模拟 LR 和 SC 之间发生一次外部写入
		}
		runWord(t, c, tc.code)
		if c.X[3] != tc.want {
			t.Fatalf("第 %d 步，x3=%x，期望 %x", i, c.X[3], tc.want)
		}
	}
	if v, _ := r.Read(c.X[1], 4); v != 13 {
		t.Fatal("AMOADD.W 写回错误", v)
	}
}

func TestBoxing(t *testing.T) {
	c, _ := setup()
	c.X[1] = 0x3f800000
	runWord(t, c, 0xf00081d3) // fmv.w.x f3, x1
	if c.F[3] != 0xffffffff3f800000 {
		t.Fatalf("单精度装箱错误 %x", c.F[3])
	}
	c.F[1], c.F[2] = c.F[3], 0x3f800000 // f2 高 32 位无效
	runWord(t, c, 0x0020f1d3)           // fadd.s
	if c.F[3] != 0xffffffff7fc00000 {
		t.Fatalf("装箱无效时应返回标准 NaN，实际 %x", c.F[3])
	}
	c.F[1] = 0x80000000
	runWord(t, c, 0xe00081d3) // fmv.x.w 绕过装箱检查
	if c.X[3] != 0xffffffff80000000 {
		t.Fatalf("按位搬运错误 %x", c.X[3])
	}
}

func TestDynamicRounding(t *testing.T) {
	c, _ := setup()
	c.writeCSR(frm, 3)                                      // 向正无穷
	c.F[1], c.F[2] = 0xffffffff3f800000, 0xffffffff33800000 // 1 + 2^-24
	runWord(t, c, 0x0020f1d3)
	if c.F[3] != 0xffffffff3f800001 || c.CSR[fcsr]&31 != 1 {
		t.Fatal("动态舍入或 NX 错误")
	}
	c.F[2] = 0xffffffff00000000
	runWord(t, c, 0x1820f1d3) // 1 / 0
	if c.F[3] != 0xffffffff7f800000 || c.CSR[fcsr]&31 != 9 {
		t.Fatal("DZ 与 NX 未累积")
	}
}

func TestCSR(t *testing.T) {
	c, _ := setup()
	c.X[1] = 3
	for j, tc := range []struct{ code, old, want uint64 }{
		{0x340091f3, 0, 3}, {0x3402e1f3, 3, 7}, {0x3400b1f3, 7, 4},
		{0x3402d1f3, 4, 5}, {0x3400a1f3, 5, 7}, {0x3402f1f3, 7, 2},
	} {
		runWord(t, c, tc.code)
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
		requireFault(t, err, 2, tc.code)
		if c.PC != pc || c.Priv != tc.mode {
			t.Fatalf("非法指令 %#x 改变了 PC 或特权级", tc.code)
		}
	}
}

func TestPerformanceCounters(t *testing.T) {
	c, r := setup()
	c.writeCSR(eventBase+3, 2|1<<62) // 只统计非 M 模式退休的指令
	c.writeCSR(eventBase+4, 1)
	c.X[1] = ^uint64(0)
	runWord(t, c, 0xb0409073) // csrw mhpmcounter4, x1
	if c.CSR[hpmBase+4] != c.X[1] || c.CSR[mip]&lcofi != 0 {
		t.Fatal("显式写入计数器不应同时自增")
	}
	c.writeCSR(mstatus, 1<<11)
	c.writeCSR(mepc, r.Base+32)
	runWord(t, c, 0x30200073) // mret
	if c.CSR[hpmBase+3] != 0 || c.CSR[hpmBase+4] != 0 || c.CSR[mip]&lcofi == 0 {
		t.Fatal("MRET 过滤或计数溢出错误")
	}
	if v, _ := c.readCSR(scountovf); v != 0 {
		t.Fatal("S 模式读到了未授权计数器的溢出状态")
	}
	c.writeCSR(mcounteren, 1<<4)
	if v, _ := c.readCSR(scountovf); v != 1<<4 {
		t.Fatal("缺少溢出状态")
	}
	c.writeCSR(mip, 0)
	c.writeCSR(hpmBase+4, ^uint64(0))
	runWord(t, c, 0x13)
	if c.CSR[hpmBase+3] != 1 || c.CSR[mip]&lcofi != 0 {
		t.Fatal("S 模式计数错误，或 OF 未清除就重复触发中断")
	}
}

func TestCounterWrites(t *testing.T) {
	c, r := setup()
	c.X[1] = 42
	runWord(t, c, 0xb0209073) // csrrw x0, minstret, x1
	runWord(t, c, 0xc02021f3) // csrrs x3, instret, x0
	if c.X[3] != 42 || c.CSR[minstret] != 43 {
		t.Fatal("显式写入的计数值不应额外加一")
	}
	runWord(t, c, 0xb0009073) // csrrw x0, mcycle, x1
	c.CSR[mtvec], c.CSR[mcountinhibit] = r.Base+64, 1
	runWord(t, c, 0x73)
	if c.CSR[mcycle] != 42 || c.CSR[minstret] != 44 {
		t.Fatal("周期计数已暂停，陷阱入口仍应遵守 mcountinhibit")
	}
	// 同一批内的 CSR 读取要看到前两条 ADDI，不能把读取自身也算进去。
	r.Write(c.PC, 8, 0x0010809300108093)
	r.Write(c.PC+8, 4, 0xc02021f3)
	var steps uint64
	_, err := c.RunUntil(&steps, 3, new(atomic.Uint64), 0)
	if err != nil || c.X[3] != 46 || c.CSR[minstret] != 47 || c.CSR[mcycle] != 42 {
		t.Fatalf("连续执行后计数错误，instret=%d/%d cycle=%d err=%v", c.X[3], c.CSR[minstret], c.CSR[mcycle], err)
	}
}

func TestUserCountersAndFences(t *testing.T) {
	c, _ := setup()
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
	runWord(t, c, 0x8330000f) // FENCE.TSO
	c.Priv = ModeS
	runWord(t, c, 0x0000100f) // FENCE.I
	if status, _ := c.readCSR(sstatus); status>>32&3 != 2 {
		t.Fatal("UXLEN 应固定为 64")
	}
}
