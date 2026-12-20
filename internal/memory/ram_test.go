package memory

import (
	"bytes"
	"testing"
)

func TestRAM(t *testing.T) {
	const base = 0x80000000
	ram := RAM{Base: base, Data: make([]byte, 8)}
	want := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	for size, expected := range map[int]uint64{1: 1, 2: 0x0201, 4: 0x04030201, 8: 0x0807060504030201} {
		addr := base + uint64(8-size) // 恰好写到 RAM 末尾
		if err := ram.Write(addr, size, 0x0807060504030201); err != nil {
			t.Fatal(err)
		}
		got, err := ram.Read(addr, size)
		if err != nil || got != expected || !bytes.Equal(ram.Data[8-size:], want[:size]) {
			t.Fatalf("%d 字节小端读写错误，得到 %#x", size, got)
		}
	}

	// 越界写必须保持原有字节不变。
	before := bytes.Clone(ram.Data)
	for addr, size := range map[uint64]int{base - 1: 1, base: 3, base + 7: 2, base + 8: 1, ^uint64(0): 8} {
		_, readErr := ram.Read(addr, size)
		writeErr := ram.Write(addr, size, 0xff)
		if readErr == nil || writeErr == nil || !bytes.Equal(ram.Data, before) {
			t.Fatalf("应拒绝地址 %#x 的 %d 字节访问", addr, size)
		}
	}
}

func TestSharedCode(t *testing.T) {
	r := New(0, (groupCount+2)*PageSize, true)
	var cache CodeCache
	var page CodePage
	r.RunAlone(func() { page, _ = r.Code(0, &cache) })
	if !page.Changed(&r) {
		t.Fatal("恢复并行时不能继续直接读取 RAM")
	}
	page, _ = r.Code(0, &cache)
	r.Write((groupCount+1)*PageSize, 4, 1) // 与第 0 页共用一把锁
	if page.Changed(&r) {
		t.Fatal("其他物理页不应影响第 0 页")
	}
	next, _ := r.Code(PageSize, &cache)
	r.RunAlone(func() {
		r.Write(PageSize-1, 2, 0x1234)
		if v, ok := r.ReadDirect(PageSize-1, 2); !ok || v != 0x1234 {
			t.Fatal("单独运行时未读回写入值")
		}
	})
	if _, ok := r.ReadDirect(0, 1); ok {
		t.Fatal("恢复并行时禁止直接读取 RAM")
	}
	if v, _ := r.Read(PageSize-1, 2); v != 0x1234 || !page.Changed(&r) || !next.Changed(&r) {
		t.Fatal("跨页写入应使两页同时失效")
	}
}

func TestDMAReservations(t *testing.T) {
	r := New(0, PageSize, true)
	for hart := range uint64(32) {
		r.LoadReserved(hart, hart*64, 8)
	}
	// 两个字节横跨第 0、1 块的边界。后面 30 个 hart 仍可写回。
	var dma DMA
	buf, err := r.MapDMA(&dma, 63, 2)
	if err != nil {
		t.Fatal(err)
	}
	dma.Lock(&r)
	buf[0], buf[1] = 1, 2
	r.MarkWritten(63, 2)
	dma.Unlock(&r)
	for hart := range uint64(32) {
		if r.StoreConditional(hart, hart*64, 8, 1) != (hart >= 2) {
			t.Fatalf("hart %d 的保留范围错误", hart)
		}
	}
}

func TestDMAPageLocks(t *testing.T) {
	r := New(0x80000000, 5<<20, true)
	var dma DMA
	// 两个缓冲区跨页且重叠，只应锁住前两页所在的组。
	for _, addr := range []uint64{r.Base + PageSize - 4, r.Base + PageSize} {
		if _, err := r.MapDMA(&dma, addr, 8); err != nil {
			t.Fatal(err)
		}
	}
	dma.Lock(&r)
	defer dma.Unlock(&r)
	for _, page := range []uint64{0, 1, 256, 512, 768, 1024 + 2} {
		mu := &r.shared.group(page).mu
		free := mu.TryLock()
		if free {
			mu.Unlock()
		}
		if free != (page > 1) {
			t.Fatalf("第 %d 页的 DMA 锁状态错误", page)
		}
	}
}
