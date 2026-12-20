package memory

import (
	"sync"
	"sync/atomic"
)

const PageSize = 4096

// 物理页按页号分组共用锁，版本号则每页独立。写入其他页不会破坏 LR 的保留。
type sharedRAM [256]pageGroup

type pageGroup struct {
	mu       sync.Mutex
	versions []atomic.Uint64
	_        [32]byte // 让相邻锁分开，避免不同 hart 反复争用同一条宿主缓存行。
}

func New(base uint64, size int, shared bool) RAM {
	r := RAM{Base: base, Data: make([]byte, size)}
	if shared {
		r.shared = new(sharedRAM)
		groupBytes := len(r.shared) * PageSize
		for i := range r.shared {
			r.shared[i].versions = make([]atomic.Uint64, max(8, (size+groupBytes-1)/groupBytes))
		}
	}
	return r
}

// 调度器确认只有一个 hart 在执行时，访存和 DMA 可省锁，写入仍会更新页版本。
func (r *RAM) RunAlone(run func()) {
	r.exclusive = true
	defer func() { r.exclusive = false }()
	run()
}

func (r *RAM) parallel() bool { return r.shared != nil && !r.exclusive }

func (s *sharedRAM) group(page uint64) *pageGroup {
	return &s[page%uint64(len(s))]
}

func (s *sharedRAM) version(page uint64) *atomic.Uint64 {
	return &s.group(page).versions[page/uint64(len(s))]
}

// 版本 0 表示还没有取指副本或原子操作引用过这一页。持锁或独占 RAM 时才可初始化。
func observe(v *atomic.Uint64) uint64 {
	if n := v.Load(); n != 0 {
		return n
	}
	v.Store(1)
	return 1
}

func (s *sharedRAM) invalidate(page uint64) {
	v := s.version(page)
	if v.Load() != 0 {
		v.Add(1)
	}
}

func (s *sharedRAM) read(offset uint64, data []byte) uint64 {
	if offset%PageSize+uint64(len(data)) > PageSize {
		var v uint64
		for i := range data {
			v |= s.read(offset+uint64(i), data[i:i+1]) << (8 * i)
		}
		return v
	}
	mu := &s.group(offset / PageSize).mu
	mu.Lock()
	v := load(data)
	mu.Unlock()
	return v
}

func (s *sharedRAM) write(offset uint64, data []byte, value uint64) {
	if offset%PageSize+uint64(len(data)) > PageSize {
		for i := range data {
			s.write(offset+uint64(i), data[i:i+1], value>>(8*i))
		}
		return
	}
	page := offset / PageSize
	mu := &s.group(page).mu
	mu.Lock()
	store(data, value)
	s.invalidate(page)
	mu.Unlock()
}

// Atomic 用于已检查地址和对齐的 AMO、LR/SC 和页表更新。并行时，读、判断和写回共用一把锁。
func (r *RAM) Atomic(addr uint64, size int, update func(value, version uint64) (uint64, bool)) (uint64, bool) {
	offset := addr - r.Base
	page := offset / PageSize
	data := r.Data[offset : offset+uint64(size)]
	var version uint64
	if r.shared != nil {
		if !r.exclusive {
			mu := &r.shared.group(page).mu
			mu.Lock()
			defer mu.Unlock()
		}
		version = observe(r.shared.version(page))
	} else {
		version = r.writes
	}
	old := load(data)
	v, write := update(old, version)
	if write {
		store(data, v)
		r.MarkWritten(addr, uint64(size))
	}
	return old, write
}

// 独占 RAM 时可直接取指。并行时各 hart 在锁内复制代码，后续取指只检查版本号。
type CodePage struct {
	Data    *[PageSize]byte
	version *atomic.Uint64
	seen    uint64
}

// 每个 hart 保留最近用过的物理页副本，跨页调用、返回时可复用。
type CodeCache [16]struct {
	CodePage
	data [PageSize]byte
}

func (p *CodePage) Changed(r *RAM) bool {
	if p.version != nil {
		return p.version.Load() != p.seen
	}
	// 独占时引用的是 RAM 原文。重新并行后必须先换成自己的副本。
	return r.parallel()
}

func (r *RAM) Code(addr uint64, cache *CodeCache) (CodePage, bool) {
	data := r.bytes(addr, PageSize)
	if data == nil {
		return CodePage{}, false
	}
	if !r.parallel() {
		return CodePage{Data: (*[PageSize]byte)(data)}, true
	}
	page := (addr - r.Base) / PageSize
	slot := &cache[page%uint64(len(cache))]
	version := r.shared.version(page)
	// 每个物理页的版本号有独立地址，可同时用作缓存标识。
	if slot.version == version && !slot.Changed(r) {
		return slot.CodePage, true
	}
	mu := &r.shared.group(page).mu
	mu.Lock()
	copy(slot.data[:], data)
	slot.CodePage = CodePage{&slot.data, version, observe(version)}
	mu.Unlock()
	return slot.CodePage, true
}

// 一条 DMA 链可能跨任意多页。并行时按固定顺序锁住所有组，设备可直接访问 RAM。
func (r *RAM) LockDMA() {
	if r.parallel() {
		for i := range r.shared {
			r.shared[i].mu.Lock()
		}
	}
}

func (r *RAM) UnlockDMA() {
	if r.parallel() {
		for i := range r.shared {
			r.shared[i].mu.Unlock()
		}
	}
}

// MarkWritten 由持锁或独占 RAM 的写入方调用，让保留和取指副本同时失效。
func (r *RAM) MarkWritten(addr, length uint64) {
	if length == 0 {
		return
	}
	if r.shared == nil {
		r.writes++
		return
	}
	offset := addr - r.Base
	for page := offset / PageSize; page <= (offset+length-1)/PageSize; page++ {
		r.shared.invalidate(page)
	}
}
