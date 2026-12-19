package cpu

import (
	"bufio"
	"fmt"
	"os"
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

func setup() (*CPU, *memory.RAM) {
	c := &CPU{}
	c.Reset(0x80000000)
	// 这些指令测试没有固件，代替 M 模式固件开放全部地址供 S/U 访问。
	c.writeCSR(pmpaddr0, ^uint64(0))
	c.writeCSR(pmpcfg0, 0x1f)
	return c, &memory.RAM{Base: c.PC, Data: make([]byte, 512)}
}

func runWord(t *testing.T, c *CPU, r *memory.RAM, code uint64) Trace {
	t.Helper()
	if err := r.Write(c.PC, 4, code); err != nil {
		t.Fatal(err)
	}
	trace, err := c.Step(r)
	if err != nil {
		t.Fatalf("%#x: %v", code, err)
	}
	return trace
}

// testdata 中每条机器码都来自指令表对应的 GNU 汇编示例。
// 这里逐条检查分发、长度和异常。具体计算结果由各扩展测试核对。
func TestInstructionList(t *testing.T) {
	f, err := os.Open("testdata/encodings.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	seen := map[string]bool{}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		var name string
		var code uint64
		if _, err := fmt.Sscanf(lines.Text(), "%x %s", &code, &name); err != nil {
			t.Fatal(err)
		}
		if seen[name] {
			t.Fatal("重复指令", name)
		}
		seen[name] = true
		t.Run(name, func(t *testing.T) {
			c, r := setup()
			for j := 1; j < 32; j++ {
				c.X[j] = r.Base + 128
			}
			size := 4
			if code&3 != 3 {
				size = 2
			}
			if err := r.Write(c.PC, size, code); err != nil {
				t.Fatal(err)
			}
			got, err := c.Step(r)
			if got.Name != name || got.Word != uint32(code) || got.Length != size {
				t.Fatalf("译码错误 %+v", got)
			}
			if name == "ECALL" || name == "EBREAK" || name == "C.EBREAK" {
				cause := uint64(3)
				if name == "ECALL" {
					cause = 11
				}
				if ex, ok := err.(*Exception); !ok || ex.Code != cause {
					t.Fatalf("异常错误 %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if c.X[0] != 0 {
				t.Fatal("x0 被改写")
			}
		})
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 197 {
		t.Fatalf("指令表有 %d 项", len(seen))
	}
}

func TestMixedProgram(t *testing.T) {
	// testdata/sum.s 的反汇编结果，32 位的 SD 从 0x8000000E 开始。
	c, r := setup()
	end := c.PC
	for _, code := range []uint64{0x297, 0x4429, 0x4481, 0x94a2, 0x147d, 0xfc75,
		0x0492b023, 0x0402b503, 0xd22570d3, 0x0210f153, 0xc22175d3} {
		size := 4
		if code&3 != 3 {
			size = 2
		}
		if err := r.Write(end, size, code); err != nil {
			t.Fatal(err)
		}
		end += uint64(size)
	}
	for range 38 {
		if _, err := c.Step(r); err != nil {
			t.Fatal(err)
		}
	}
	result, err := r.Read(r.Base+64, 8)
	if err != nil || result != 55 || c.X[10] != 55 || c.X[11] != 110 || c.PC != end {
		t.Fatalf("PC=%#x RAM=%d x10=%d x11=%d", c.PC, result, c.X[10], c.X[11])
	}
}

func TestLinksAndFence(t *testing.T) {
	c, r := setup()
	c.X[1] = c.PC + 17
	runWord(t, c, r, 0x9082) // c.jalr x1
	if c.PC != r.Base+16 || c.X[1] != r.Base+2 {
		t.Fatal("压缩跳转返回地址错误")
	}
	runWord(t, c, r, 0x008000ef) // jal x1, .+8
	if c.PC != r.Base+24 || c.X[1] != r.Base+20 {
		t.Fatal("JAL 目标或返回地址错误")
	}
	// 先执行旧代码，再通过 FENCE.I 后的取指观察新代码。
	old := c.PC
	runWord(t, c, r, 0x00100193)
	if err := r.Write(old, 4, 0x00200193); err != nil {
		t.Fatal(err)
	}
	c.PC = old - 4
	runWord(t, c, r, 0x0000100f)
	if _, err := c.Step(r); err != nil || c.X[3] != 2 {
		t.Fatal("取指没有看到新代码")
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
	if err := r.Write(c.X[1], 4, 0xffffffff); err != nil {
		t.Fatal(err)
	}
	// 预先装入整段程序，避免测试自身的写入破坏保留。
	for j, code := range []uint64{0x1000a1af, 0x1820a1af, 0x1820a1af, 0x1000a1af, 0x1820a1af, 0x0620a1af} {
		if err := r.Write(c.PC+uint64(4*j), 4, code); err != nil {
			t.Fatal(err)
		}
	}
	for j, want := range []uint64{^uint64(0), 0, 1, 4, 1, 9} {
		if j == 4 {
			if err := r.Write(c.X[1], 4, 9); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := c.Step(r); err != nil || c.X[3] != want {
			t.Fatalf("第 %d 步，x3=%x，%v", j, c.X[3], err)
		}
	}
	if v, _ := r.Read(c.X[1], 4); v != 13 {
		t.Fatal("AMOADD.W 写回错误", v)
	}
}
