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
	})
}

func TestWriteAndWake(t *testing.T) {
	m := New(8192, 2, 1)
	defer m.Close()
	base := m.RAM.Base
	m.Write(base, 4, 0x10500073)      // wfi
	m.Write(base+4, 4, 0x00108093)    // addi x1, x1, 1
	m.Write(base+4096, 4, 0x00000013) // nop
	m.Write(base+4100, 4, 0x0020a023) // sw x2, 0(x1)
	m.Write(base+4104, 4, 0x0041a023) // sw x4, 0(x3)
	m.Write(base+4108, 4, 0x10500073) // wfi
	a, b := &m.Harts[0], &m.Harts[1]
	a.PC = base + 4096
	b.CSR[0x304] = 1 << 3
	if _, err := m.Run(1); err != nil {
		t.Fatal(err)
	}
	// 只有 hart 0 在运行。它改写 hart 1 已缓存的指令，然后通过 MSIP 唤醒它。
	a.X[1], a.X[2] = base+4, 0x00708093 // addi x1, x1, 7
	a.X[3], a.X[4] = m.CLINT.Base+4, 1
	if idle, err := m.Run(3); err != nil || idle != 0 {
		t.Fatalf("软件中断未送达，idle=%d %v", idle, err)
	}
	if _, err := m.Run(1); err != nil || b.X[1] != 7 || !a.waiting {
		t.Fatalf("唤醒后未执行新指令，x1=%d %v", b.X[1], err)
	}
}
