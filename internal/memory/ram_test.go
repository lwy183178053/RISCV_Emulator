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
	r := New(0, 257*PageSize, true)
	var cache CodeCache
	var page CodePage
	r.RunAlone(func() { page, _ = r.Code(0, &cache) })
	if !page.Changed(&r) {
		t.Fatal("恢复并行时不能继续直接读取 RAM")
	}
	page, _ = r.Code(0, &cache)
	r.Write(256*PageSize, 4, 1) // 与第 0 页共用一把锁
	if page.Changed(&r) {
		t.Fatal("其他物理页不应影响第 0 页")
	}
	next, _ := r.Code(PageSize, &cache)
	r.Write(PageSize-1, 2, 0x1234)
	if v, _ := r.Read(PageSize-1, 2); v != 0x1234 || !page.Changed(&r) || !next.Changed(&r) {
		t.Fatal("跨页写入应使两页同时失效")
	}
}
