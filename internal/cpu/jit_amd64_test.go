//go:build windows || linux

package cpu

import (
	"bytes"
	"math/rand/v2"
	"sync/atomic"
	"testing"
	"unsafe"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

func TestJIT(t *testing.T) {
	// 本机代码使用这些偏移读取已有的 TLB。结构改变时在测试阶段报错。
	var env nativeEnv
	if unsafe.Sizeof(translation{}) != 16 || unsafe.Offsetof(env.ram) != 8 ||
		unsafe.Offsetof(env.base) != 16 || unsafe.Offsetof(env.codePage) != 24 ||
		unsafe.Offsetof(env.readTag) != 32 || unsafe.Offsetof(env.writeTag) != 40 ||
		unsafe.Offsetof(env.versions) != 48 || unsafe.Sizeof(atomic.Uint64{}) != 8 {
		t.Fatal("请同步更新即时编译的访存偏移")
	}
	a, ra := setupRAM(3*pageSize, false)
	b, rb := setupRAM(3*pageSize, false)
	if err := b.EnableJIT(); err != nil {
		t.Fatal(err)
	}
	defer b.CloseJIT()
	rng := rand.New(rand.NewPCG(3127, 42))
	for test := range 120 {
		// 用不同的整数、移位、访存和压缩编码组成小循环，检查热编译、回退和原址改写。
		regs := [32]uint64{}
		for i := 1; i < 32; i++ {
			regs[i] = rng.Uint64()
		}
		regs[2] = ra.Base + pageSize
		a.X, b.X = regs, regs
		a.PC, b.PC = ra.Base, rb.Base
		for j := range 12 {
			rd, rs1, rs2 := rng.Uint32N(28)+3, rng.Uint32N(32), rng.Uint32N(32)
			code := uint32(0x33) | rd<<7 | rs1<<15 | rs2<<20 | rng.Uint32N(8)<<12
			switch rng.IntN(8) {
			case 0:
				code = 0x1b | rd<<7 | rs1<<15 | rng.Uint32N(4096)<<20
			case 1:
				code = code&^0x7000 | 0x02000000
			case 2:
				code = 0x03 | rd<<7 | 2<<15 | rng.Uint32N(7)<<12 | rng.Uint32N(86)<<20
			case 3:
				code = 0x23 | 2<<15 | rs2<<20 | rng.Uint32N(4)<<12 | rng.Uint32N(32)<<7
			case 4:
				code = 0x00850085 // 两条 C.ADDI
			case 5:
				code = 0x4000003b | rd<<7 | rs1<<15 | rs2<<20
			case 6:
				if j < 11 {
					f := [...]uint32{0, 1, 4, 5, 6, 7}
					code = 0x463 | rs1<<15 | rs2<<20 | f[rng.IntN(len(f))]<<12 // 条件成立跳过下一字
				}
			}
			ra.Write(ra.Base+uint64(j)*4, 4, uint64(code))
		}
		ra.Write(ra.Base+48, 4, 0xfd1ff06f) // J -48
		copy(rb.Data, ra.Data)
		for _, c := range []*CPU{a, b} {
			var n uint64
			for n < 2037 {
				_, err := c.RunUntil(&n, 2037, new(atomic.Uint64), 0)
				if err != nil {
					t.Fatal(test, err)
				}
			}
		}
		if a.PC != b.PC || a.X != b.X || a.CSR != b.CSR || !bytes.Equal(ra.Data, rb.Data) {
			t.Fatalf("第 %d 段与解释器结果不同，PC=%x/%x", test, a.PC, b.PC)
		}
	}
	if b.jit == nil || b.jit.used == 0 {
		t.Fatal("测试没有生成任何机器码")
	}
}

func TestJITSharedRAM(t *testing.T) {
	c, r := setupRAM(4*pageSize, true)
	if err := c.EnableJIT(); err != nil {
		t.Fatal(err)
	}
	defer c.CloseJIT()
	// ld x1,0(x2) / addi x1,x1,1 / sd x1,0(x2) / j -12
	r.Write(c.PC, 8, 0x0010809300013083)
	r.Write(c.PC+8, 8, 0xff5ff06f00113023)
	run := func() {
		var n uint64
		if _, err := c.RunUntil(&n, 400, new(atomic.Uint64), 0); err != nil || n != 400 {
			t.Fatalf("执行进度 %d %v", n, err)
		}
	}
	c.X[2] = r.Base + pageSize
	r.RunAlone(run)
	if v, _ := r.Read(c.X[2], 8); v != 100 || c.jit.used == 0 {
		t.Fatalf("独占共享 RAM 时未正确编译循环，结果 %d", v)
	}
	c.X[2] += pageSize
	r.LoadReserved(1, c.X[2], 8)
	r.RunAlone(run)
	if r.StoreConditional(1, c.X[2], 8, 0) {
		t.Fatal("本机代码写入后仍保留了另一个 hart 的 LR")
	}
	c.X[2] += pageSize
	copyPage, _ := r.Code(c.X[2], new(memory.CodeCache))
	r.RunAlone(run)
	if !copyPage.VersionChanged() {
		t.Fatal("本机代码写入后取指副本未失效")
	}
	run()
	if v, _ := r.Read(c.X[2], 8); v != 200 || c.jit.mode != jitParallel {
		t.Fatal("恢复并行后仍在使用独占模式代码")
	}
	// 同一 PC 从访存循环改成整数循环，旧的跳过记录必须失效。
	used := c.jit.used
	r.Write(c.PC, 8, 0x0010809300108093)
	r.Write(c.PC+8, 4, 0x00108093)
	run()
	if c.jit.used == used || c.X[1] != 500 {
		t.Fatal("并行代码改写后未重新编译", c.X[1])
	}
}

func TestJITBreakpointAndCodeWrite(t *testing.T) {
	c, r := setupRAM(2*pageSize, false)
	if err := c.EnableJIT(); err != nil {
		t.Fatal(err)
	}
	defer c.CloseJIT()
	r.Write(c.PC, 8, 0x0011011300108093) // ADDI x1 和 ADDI x2
	r.Write(c.PC+8, 4, 0xff9ff06f)       // J -8
	var n uint64
	run := func(end uint64) error {
		_, err := c.RunUntil(&n, end, new(atomic.Uint64), 0)
		return err
	}
	if err := run(120); err != nil || c.X[1] != 40 || c.jit.used == 0 {
		t.Fatal("循环未进入 JIT", err)
	}
	r.Write(c.PC+4, 4, 0x00410113)
	if err := run(150); err != nil || c.X[2] != 80 {
		t.Fatal("仍在使用改写前的代码", err)
	}
	c.CSR[mstatus] |= mIE
	c.writeCSR(tdata1, 2<<60|1<<6|executePerm)
	c.writeCSR(tdata2, c.PC+4)
	requireFault(t, run(180), 3, r.Base+4)
	if n != 151 || c.X[2] != 80 {
		t.Fatal("JIT 跳过断点")
	}
}
