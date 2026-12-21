package machine

import "fmt"

// 每轮每个 hart 最多执行的步数。定时器、WFI 和停机会提前结束执行。
const DefaultQuantum = 64 * 1024

// Run 让就绪的 hart 并行执行。只有一个 hart 就绪时直接在调用方运行。
// 轮次之间所有 hart 都已暂停，主循环可安全地收发串口和网络数据。
func (m *Machine) Run(quantum int) (uint64, error) {
	if quantum <= 0 || m.Stopped {
		return 0, nil
	}
	m.elapsed = 0
	active, runnable := 0, 0
	for id := range m.Harts {
		h := &m.Harts[id]
		h.port.steps = 0
		h.err = nil
		if h.waiting {
			m.signals(id)
			h.waiting = h.EnabledInterrupts() == 0
		}
		if !h.waiting {
			if active == 0 {
				runnable = id
			}
			active++
		}
		// 就绪的 hart 也可能在本轮中途执行 WFI。其他 hart 最多走到它的定时器到期。
		if len(m.Harts) > 1 {
			quantum = int(m.untilTimer(id, uint64(quantum)))
		}
	}
	if active == 0 {
		return m.idleTicks(), nil
	}
	if active == 1 {
		m.RAM.RunAlone(func() { m.runHart(runnable, quantum) })
	} else {
		m.runParallel(runnable, active, quantum)
	}
	for id := range m.Harts {
		h := &m.Harts[id]
		m.advance(h.port.steps)
		if h.err != nil {
			return 0, fmt.Errorf("hart %d PC=%#x %w", id, h.PC, h.err)
		}
	}
	return m.idleTicks(), nil
}

// 第一个就绪的 hart 在当前 goroutine 执行。即使 hart 0 休眠也少唤醒一个工作线程。
func (m *Machine) runParallel(first, active, quantum int) {
	m.round.Add(active - 1)
	for id := first + 1; id < len(m.Harts); id++ {
		h := &m.Harts[id]
		if h.waiting {
			continue
		}
		if h.work == nil {
			work := make(chan int, 1)
			h.work = work
			m.workers.Go(func() {
				for n := range work {
					m.runHart(id, n)
					m.round.Done()
				}
			})
		}
		h.work <- quantum
	}
	m.runHart(first, quantum)
	m.round.Wait()
}

// 每个 hart 只修改自己的寄存器。外设变化或定时器到期时才持锁更新中断线。
func (m *Machine) runHart(id, quantum int) {
	h := &m.Harts[id]
	b := &h.port
	var seen, next uint64
	for b.steps < uint64(quantum) {
		if b.steps == next || b.changes.Load() != seen || h.TimerChanged() {
			b.mu.Lock()
			b.advance(b.steps)
			m.signals(id)
			seen = b.changes.Load()
			next = b.elapsed + m.untilTimer(id, uint64(quantum)-b.elapsed)
			stopped := b.Stopped
			b.mu.Unlock()
			if stopped {
				return
			}
		}
		idle, err := h.RunUntil(&b.steps, next, &b.changes, seen)
		if err != nil {
			h.err = err
			return
		}
		if idle {
			h.waiting = true
			return
		}
		if h.Yielded() {
			return
		}
	}
}

// 到最近的定时器、RTC 闹钟或 mtime 回绕还有多少纳秒。
func (m *Machine) untilTimer(id int, ticks uint64) uint64 {
	now := m.CLINT.MTime
	ticks = m.Harts[id].UntilSupervisorTimer(now, ticks)
	if cmp := m.CLINT.MTimeCmp[id]; cmp > now {
		ticks = min(ticks, cmp-now)
	}
	if now != 0 {
		ticks = min(ticks, -now)
	}
	// 已经到点的闹钟由 signals 立即处理，不能把本轮步数压到零。
	if t := m.RTC.now(now); m.RTC.armed && m.RTC.alarm > t {
		ticks = min(ticks, m.RTC.alarm-t)
	}
	return ticks
}

// 其他 hart 可能刚刚发来软件中断。全部仍在 WFI 时，才允许主循环等待输入。
func (m *Machine) idleTicks() uint64 {
	ticks := uint64(Timebase / 100)
	for id := range m.Harts {
		h := &m.Harts[id]
		if !h.waiting {
			return 0
		}
		m.signals(id)
		if h.EnabledInterrupts() != 0 {
			return 0
		}
		ticks = m.untilTimer(id, ticks)
	}
	return ticks
}

// Close 在最后一次 Run 返回后调用。先等待各 hart 退出，再关闭磁盘。
func (m *Machine) Close() {
	for id := range m.Harts {
		if work := m.Harts[id].work; work != nil {
			close(work)
			m.Harts[id].work = nil
		}
	}
	m.workers.Wait()
	for id := range m.Harts {
		m.Harts[id].CloseJIT()
	}
	m.CloseDisks()
}
