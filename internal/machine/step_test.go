package machine

import (
	"testing"

	"github.com/lwy183178053/RISCV_Emulator/internal/cpu"
)

func TestReset(t *testing.T) {
	m := New(16)
	c := &m.CPU
	if c.Name != "MyRV64" || c.HartID != 0 || c.PC != 0x80000000 || c.Priv != cpu.ModeM {
		t.Fatal("上电状态错误")
	}
	c.Priv, c.X[1], c.F[2], c.CSR[3] = cpu.ModeU, 1, 2, 3
	c.Reset(0x1000)
	if c.PC != 0x1000 || c.Priv != cpu.ModeM || c.X[1] != 0 || c.F[2] != 0 || c.CSR[3] != 0 {
		t.Fatal("复位没有清除执行状态")
	}
}

func TestStepAddProgram(t *testing.T) {
	m := New(12)
	// 与 testdata/add.s 的 GNU 反汇编结果对照。
	for n, want := range []struct {
		word  uint32
		name  string
		rd    uint32
		value uint64
	}{
		{0x00A00093, "ADDI", 1, 10},
		{0x01400113, "ADDI", 2, 20},
		{0x002081B3, "ADD", 3, 30},
	} {
		pc := m.RAM.Base + uint64(n*4)
		if err := m.RAM.Write(pc, 4, uint64(want.word)); err != nil {
			t.Fatal(err)
		}
		got, err := m.Step()
		if err != nil {
			t.Fatal(err)
		}
		if got != (cpu.Trace{PC: pc, Word: want.word, Name: want.name, RD: want.rd, Length: 4, Dest: "x"}) || m.CPU.PC != pc+4 {
			t.Fatalf("第 %d 步记录 %+v，下一条 PC=%#x", n+1, got, m.CPU.PC)
		}
		if m.CPU.X[want.rd] != want.value || m.CPU.X[0] != 0 {
			t.Fatalf("第 %d 步寄存器错误 %v", n+1, m.CPU.X)
		}
	}
}

func TestAddEdges(t *testing.T) {
	for _, tc := range []struct {
		word uint64
		x1   uint64
		want uint64
	}{
		{0xFFF00093, 0, ^uint64(0)}, // addi x1, x0, -1
		{0x80008093, 2049, 1},       // addi x1, x1, -2048
		{0x7FF00093, 0, 2047},       // addi x1, x0, 2047
		{0x002080B3, ^uint64(0), 0}, // add x1, x1, x2，溢出回绕
		{0x00100013, 7, 7},          // addi x0, x0, 1
		{0x00208033, 7, 7},          // add x0, x1, x2
	} {
		m := New(4)
		m.CPU.X[1], m.CPU.X[2] = tc.x1, 1
		if err := m.RAM.Write(m.CPU.PC, 4, tc.word); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Step(); err != nil {
			t.Fatal(err)
		}
		if m.CPU.X[0] != 0 || m.CPU.X[1] != tc.want {
			t.Errorf("机器码 %#x，x0=%d，x1=%d，期望 x1=%d", tc.word, m.CPU.X[0], m.CPU.X[1], tc.want)
		}
	}
}

func TestFailedStepKeepsState(t *testing.T) {
	for _, tc := range []struct {
		name     string
		code     []byte
		pcOffset uint64
	}{
		{"非法 funct7", []byte{0xB3, 0x81, 0x20, 0x60}, 0},
		{"保留的压缩编码", []byte{0, 0}, 0},
		{"长指令", []byte{0x1F, 0x00}, 0},
		{"缺少高半字", []byte{0x93, 0x00}, 0},
		{"奇数地址", []byte{0, 0x93, 0, 0, 0}, 1},
		{"空内存", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(len(tc.code))
			copy(m.RAM.Data, tc.code)
			m.CPU.PC += tc.pcOffset
			before := m.CPU
			if _, err := m.Step(); err == nil || m.CPU != before {
				t.Fatal("出错时应报告错误并保持 CPU 状态不变")
			}
		})
	}
}
