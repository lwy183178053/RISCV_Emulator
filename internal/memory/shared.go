package memory

import (
	"math/bits"
	"sync"
	"sync/atomic"
)

const (
	PageSize   = 4096
	groupBits  = 10
	groupCount = 1 << groupBits
)

// 物理页按页号分组共用锁，取指副本按页检查版本，LR 保留单独按块跟踪。
type sharedRAM struct {
	groups   [groupCount]pageGroup
	versions []atomic.Uint64
}

type pageGroup struct {
	mu       sync.Mutex
	reserved reservations
}

func New(base uint64, size int, shared bool) RAM {
	r := RAM{Base: base, Data: make([]byte, size), parallel: shared}
	if shared {
		r.shared = &sharedRAM{versions: make([]atomic.Uint64, (size+PageSize-1)/PageSize)}
	}
	return r
}

// 调度器确认只有一个 hart 在执行时，访存和 DMA 可省锁，写入仍会更新页版本。
func (r *RAM) RunAlone(run func()) {
	was := r.parallel
	r.parallel = false
	defer func() { r.parallel = was }()
	run()
}

// 混入高位，避免相隔整数 MiB 的栈或缓冲区总是命中同一把锁。
func groupIndex(page uint64) uint64 {
	return (page ^ (page >> groupBits)) % groupCount
}

func (s *sharedRAM) group(page uint64) *pageGroup {
	return &s.groups[groupIndex(page)]
}

// DirectPages 只在本轮独占 RAM 时允许本机代码直接访存。
// 多 hart 还要检查页版本，非零的页可能有取指副本或 LR 保留，写入需交回 Go。
func (r *RAM) DirectPages() (bool, *atomic.Uint64) {
	if r.parallel {
		return false, nil
	}
	if r.shared == nil {
		return true, nil
	}
	return true, &r.shared.versions[0]
}

// 版本 0 表示没有取指副本和 LR 保留引用过这一页。持锁或独占 RAM 时才可初始化。
func observe(v *atomic.Uint64) uint64 {
	if n := v.Load(); n != 0 {
		return n
	}
	v.Store(1)
	return 1
}

func (s *sharedRAM) invalidate(page, offset, length uint64) {
	s.group(page).reserved.invalidate(offset, length)
	v := &s.versions[page]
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
	s.invalidate(page, offset, uint64(len(data)))
	mu.Unlock()
}

const reservationSize = 64

// 每个位对应一个 hart，只遍历在本组登记过 LR 的槽位。空间占用与 RAM 容量无关。
type reservations struct {
	active uint64
	block  [64]uint64
}

func (rs *reservations) invalidate(offset, length uint64) {
	first, last := offset/reservationSize, (offset+length-1)/reservationSize
	for mask := rs.active; mask != 0; mask &= mask - 1 {
		id := bits.TrailingZeros64(mask)
		if block := rs.block[id]; first <= block && block <= last {
			rs.active &^= 1 << id
		}
	}
}

func (r *RAM) reservations(offset uint64) *reservations {
	if r.shared == nil {
		return &r.reserved
	}
	return &r.shared.group(offset / PageSize).reserved
}

// Zawrs 只观察保留是否仍有效，不消耗它。
func (r *RAM) Reserved(hart, addr uint64) bool {
	offset := addr - r.Base
	if r.parallel {
		mu := &r.shared.group(offset / PageSize).mu
		mu.Lock()
		defer mu.Unlock()
	}
	rs := r.reservations(offset)
	return rs.active&(1<<hart) != 0 && rs.block[hart] == offset/reservationSize
}

func (r *RAM) LoadReserved(hart, addr uint64, size int) uint64 {
	offset := addr - r.Base
	v, _ := r.Atomic(addr, size, func(uint64) (uint64, bool) {
		if r.shared != nil {
			observe(&r.shared.versions[offset/PageSize])
		}
		rs := r.reservations(offset)
		rs.block[hart] = offset / reservationSize
		rs.active |= 1 << hart
		return 0, false
	})
	return v
}

func (r *RAM) StoreConditional(hart, addr uint64, size int, value uint64) bool {
	offset := addr - r.Base
	_, written := r.Atomic(addr, size, func(uint64) (uint64, bool) {
		rs := r.reservations(offset)
		return value, rs.active&(1<<hart) != 0 && rs.block[hart] == offset/reservationSize
	})
	return written
}

// Atomic 用于已检查地址和对齐的 AMO、LR/SC 和页表更新。并行时，读、判断和写回共用一把锁。
func (r *RAM) Atomic(addr uint64, size int, update func(value uint64) (uint64, bool)) (uint64, bool) {
	offset := addr - r.Base
	page := offset / PageSize
	data := r.Data[offset : offset+uint64(size)]
	if r.parallel {
		mu := &r.shared.group(page).mu
		mu.Lock()
		defer mu.Unlock()
	}
	old := load(data)
	v, write := update(old)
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

// Changed 在开始连续执行前检查。独占时直接引用 RAM，恢复并行前必须换成副本。
func (p *CodePage) Changed(r *RAM) bool {
	return p.VersionChanged() || p.version == nil && r.parallel
}

// VersionChanged 检查取指副本是否过期。同一轮内并行状态不变，只需核对版本。
func (p *CodePage) VersionChanged() bool {
	return p.version != nil && p.version.Load() != p.seen
}

func (r *RAM) Code(addr uint64, cache *CodeCache) (CodePage, bool) {
	data := r.bytes(addr, PageSize)
	if data == nil {
		return CodePage{}, false
	}
	if !r.parallel {
		return CodePage{Data: (*[PageSize]byte)(data)}, true
	}
	page := (addr - r.Base) / PageSize
	slot := &cache[(page^(page>>4))%uint64(len(cache))]
	version := &r.shared.versions[page]
	// 每个物理页的版本号有独立地址，可同时用作缓存标识。
	if slot.version == version && !slot.VersionChanged() {
		return slot.CodePage, true
	}
	mu := &r.shared.group(page).mu
	mu.Lock()
	copy(slot.data[:], data)
	slot.CodePage = CodePage{&slot.data, version, observe(version)}
	mu.Unlock()
	return slot.CodePage, true
}

// LockedPage 用于已通过整页权限检查的连续访存。释放前不能再访问其他页或外设。
type LockedPage struct {
	Data        *[PageSize]byte
	TrackWrites bool // 写入后需要调用 MarkWritten
	mu          *sync.Mutex
}

func (r *RAM) LockPage(addr uint64) LockedPage {
	offset := addr - r.Base
	p := LockedPage{Data: (*[PageSize]byte)(r.Data[offset:])}
	if r.shared == nil {
		p.TrackWrites = r.reserved.active != 0
		return p
	}
	page := offset / PageSize
	g := r.shared.group(page)
	if r.parallel {
		p.mu = &g.mu
		p.mu.Lock()
	}
	// 新建 LR 保留和取指副本都要持有本组的锁，整批只需判断一次。
	p.TrackWrites = g.reserved.active != 0 || r.shared.versions[page].Load() != 0
	return p
}

func (p LockedPage) Unlock() {
	if p.mu != nil {
		p.mu.Unlock()
	}
}

// DMA 只锁本次请求覆盖的页组。位图去重，按组号递增加锁，允许多个缓冲区重叠。
type DMA [groupCount / 64]uint64

// MapDMA 只登记范围，所有缓冲区登记完并加锁后才能读写返回的字节。
func (r *RAM) MapDMA(d *DMA, addr, length uint64) ([]byte, error) {
	data, err := r.Range(addr, length)
	if err == nil && length != 0 && r.parallel {
		start := addr - r.Base
		first, last := start/PageSize, (start+length-1)/PageSize
		// 一组对齐的连续 groupCount 页必然覆盖所有锁，大缓冲区无需逐页扫描。
		last = min(last, (first/groupCount+2)*groupCount-1)
		for page := first; page <= last; page++ {
			i := groupIndex(page)
			d[i/64] |= 1 << (i % 64)
		}
	}
	return data, err
}

func (d *DMA) each(r *RAM, fn func(*sync.Mutex)) {
	if !r.parallel {
		return
	}
	for i, mask := range d {
		for ; mask != 0; mask &= mask - 1 {
			fn(&r.shared.groups[64*i+bits.TrailingZeros64(mask)].mu)
		}
	}
}

func (d *DMA) Lock(r *RAM)   { d.each(r, (*sync.Mutex).Lock) }
func (d *DMA) Unlock(r *RAM) { d.each(r, (*sync.Mutex).Unlock) }

// MarkWritten 由持锁或独占 RAM 的写入方调用，让保留和取指副本同时失效。
func (r *RAM) MarkWritten(addr, length uint64) {
	if length == 0 {
		return
	}
	offset := addr - r.Base
	if r.shared == nil {
		r.reserved.invalidate(offset, length)
		return
	}
	for page := offset / PageSize; page <= (offset+length-1)/PageSize; page++ {
		r.shared.invalidate(page, offset, length)
	}
}
