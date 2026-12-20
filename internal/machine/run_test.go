package machine

import (
	"sync"
	"testing"
	"testing/synctest"
)

// 每个 hart 都读到 time 后才能继续。退回串行调度会被 synctest 报告为死锁。
type rendezvous struct {
	*Bus
	ready *sync.WaitGroup
}

func (b rendezvous) Time() uint64 {
	b.ready.Done()
	b.ready.Wait()
	return b.Bus.Time()
}

func TestParallelHarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New(8192, 2, 2)
		defer m.Close()
		base := m.RAM.Base
		m.Write(base, 4, 0xc0102273)   // rdtime x4
		m.Write(base+4, 4, 0x0020b1af) // amoadd.d x3, x2, (x1)
		m.Write(base+8, 4, 0xffdff06f) // jal x0, -4
		m.CLINT.MTime = 100
		var ready sync.WaitGroup
		ready.Add(len(m.Harts))
		for i := range m.Harts {
			h := &m.Harts[i]
			h.Reset(base, rendezvous{&h.port, &ready})
			h.X[1], h.X[2] = base+4096, 1
		}
		// 同一组 goroutine 连续运行两轮，竞争同一个计数器。
		for _, n := range []int{1025, 1024} {
			if _, err := m.Run(n); err != nil {
				t.Fatal(err)
			}
		}
		if v, _ := m.Read(base+4096, 8); v != 4*1024 || m.CLINT.MTime != 100+2049 {
			t.Fatalf("计数=%d，mtime=%d", v, m.CLINT.MTime)
		}
		for i := range m.Harts {
			if m.Harts[i].X[4] != 100 {
				t.Fatal("各 hart 应读到同一轮的起始时间")
			}
		}
		// hart 0 休眠，上一轮使用工作 goroutine 的 hart 1 接手主循环。
		m.Harts[0].waiting = true
		if _, err := m.Run(2); err != nil {
			t.Fatal(err)
		}
		if v, _ := m.Read(base+4096, 8); v != 4*1024+3 {
			t.Fatalf("剩余三个 hart 应分别加一，计数=%d", v)
		}
	})
}

func TestWriteAndWake(t *testing.T) {
	m := New(8192, 2, 1)
	defer m.Close()
	base := m.RAM.Base
	m.Write(base, 4, 0x10500073)      // wfi
	m.Write(base+4, 4, 0x00108093)    // addi x1, x1, 1
	m.Write(base+4096, 4, 0x0000a223) // sw x0, 4(x1)，缓存同一页的写权限
	m.Write(base+4100, 4, 0x0020a023) // sw x2, 0(x1)
	m.Write(base+4104, 4, 0x0041a023) // sw x4, 0(x3)
	m.Write(base+4108, 4, 0x10500073) // wfi
	a, b := &m.Harts[0], &m.Harts[1]
	a.PC = base + 4096
	a.X[1], a.X[2] = base+4, 0x00708093 // addi x1, x1, 7
	b.CSR[0x304] = 1 << 3
	if _, err := m.Run(1); err != nil {
		t.Fatal(err)
	}
	// 只有 hart 0 在运行。它改写 hart 1 已缓存的指令，然后通过 MSIP 唤醒它。
	a.X[3], a.X[4] = m.CLINT.Base+4, 1
	if idle, err := m.Run(3); err != nil || idle != 0 {
		t.Fatalf("软件中断未送达，idle=%d %v", idle, err)
	}
	if _, err := m.Run(1); err != nil || b.X[1] != 7 || !a.waiting {
		t.Fatalf("唤醒后未执行新指令，x1=%d %v", b.X[1], err)
	}
}

func BenchmarkRun(b *testing.B)     { benchmarkRun(b, 1) }
func BenchmarkRunFour(b *testing.B) { benchmarkRun(b, 4) }

// 各 hart 共用代码，各自访问一页数据。每轮与虚拟机使用相同的执行预算。
func benchmarkRun(b *testing.B, harts int) {
	const steps = DefaultQuantum
	const add, loop = 0x00108093, 0xff5ff06f // addi x1, x1, 1 和 jal x0, -12
	for _, tc := range []struct {
		name string
		code [4]uint64
	}{
		{"Integer", [4]uint64{add, add, add, loop}},
		{"Memory", [4]uint64{0x00013083, add, 0x00113023, loop}}, // ld、addi、sd、jal
		// 每个 32 位字包含两条压缩指令，先执行 4 条 C.SDSP，再执行 3 条 C.LDSP 和 C.J。
		{"Stack", [4]uint64{0xe422e006, 0xec4ae826, 0x642264c2, 0xbfcd6082}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			m := New((harts+1)*4096, harts, 1)
			defer m.Close()
			for i := range m.Harts {
				m.Harts[i].X[2] = m.RAM.Base + uint64(i+1)*4096
			}
			for i, word := range tc.code {
				if err := m.Write(m.RAM.Base+uint64(4*i), 4, word); err != nil {
					b.Fatal(err)
				}
			}
			for b.Loop() {
				if _, err := m.Run(steps); err != nil {
					b.Fatal(err)
				}
			}
			var retired uint64
			for i := range m.Harts {
				h := &m.Harts[i]
				if h.CSR[0xb02] != uint64(b.N)*steps || h.PC != m.RAM.Base {
					b.Fatalf("hart %d 指令数或循环终点错误，minstret=%d PC=%#x", i, h.CSR[0xb02], h.PC)
				}
				retired += h.CSR[0xb02]
			}
			b.ReportMetric(float64(retired)/b.Elapsed().Seconds()/1e6, "MIPS")
		})
	}
}
