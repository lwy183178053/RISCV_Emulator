package memory

import (
	"bytes"
	"testing"
)

func TestLittleEndian(t *testing.T) {
	for size, expected := range map[int]uint64{
		1: 0x01, 2: 0x0201, 4: 0x04030201, 8: 0x0807060504030201,
	} {
		ram := RAM{Base: 0x80000000, Data: make([]byte, 8)}
		addr := ram.Base + uint64(8-size) // 恰好写到最后一个字节
		if err := ram.Write(addr, size, 0x0807060504030201); err != nil {
			t.Fatal(err)
		}
		want := []byte{1, 2, 3, 4, 5, 6, 7, 8}
		if !bytes.Equal(ram.Data[8-size:], want[:size]) {
			t.Fatalf("写入 %d 字节时顺序错误 %x", size, ram.Data)
		}
		value, err := ram.Read(addr, size)
		if err != nil || value != expected {
			t.Fatalf("读取 %d 字节得到 %#x，错误 %v", size, value, err)
		}
	}
}

func TestRAMBounds(t *testing.T) {
	ram := RAM{Base: 0x80000000, Data: make([]byte, 8)}
	base := ram.Base
	for _, tc := range []struct {
		addr uint64
		size int
	}{
		{base - 1, 1}, {base + 8, 1}, {base + 7, 2}, {base + 5, 4},
		{base + 1, 8}, {^uint64(0), 8}, {base, 3}, {base, 0},
	} {
		if _, err := ram.Read(tc.addr, tc.size); err == nil {
			t.Errorf("错误地允许读取 %#x，长度 %d", tc.addr, tc.size)
		}
		if err := ram.Write(tc.addr, tc.size, 0xFF); err == nil || !bytes.Equal(ram.Data, make([]byte, 8)) {
			t.Errorf("错误地允许写入 %#x，长度 %d", tc.addr, tc.size)
		}
	}
}
