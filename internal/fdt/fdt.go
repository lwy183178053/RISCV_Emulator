// Package fdt 按设备树规范生成 v17 DTB。所有长度和整数均为大端。
package fdt

import "encoding/binary"

type Tree struct {
	structure, names []byte
}

func (t *Tree) word(n uint32) {
	t.structure = binary.BigEndian.AppendUint32(t.structure, n)
}

func (t *Tree) data(data []byte) {
	t.structure = append(t.structure, data...)
	for len(t.structure)%4 != 0 {
		t.structure = append(t.structure, 0)
	}
}

func (t *Tree) Begin(name string) {
	t.word(1) // FDT_BEGIN_NODE
	t.data([]byte(name + "\x00"))
}

func (t *Tree) End() { t.word(2) } // FDT_END_NODE

func (t *Tree) Property(name string, data []byte) {
	t.word(3) // FDT_PROP
	t.word(uint32(len(data)))
	t.word(uint32(len(t.names)))
	t.names = append(t.names, name+"\x00"...)
	t.data(data)
}

func (t *Tree) String(name, value string) { t.Property(name, []byte(value+"\x00")) }

func (t *Tree) Cells(name string, values ...uint32) {
	var data []byte
	for _, v := range values {
		data = binary.BigEndian.AppendUint32(data, v)
	}
	t.Property(name, data)
}

func (t *Tree) Bytes() []byte {
	// 40 字节头 + 16 字节空保留表，结构块末尾还有 FDT_END。
	size := uint32(len(t.structure) + 4)
	names := uint32(len(t.names))
	var data []byte
	for _, v := range []uint32{0xd00dfeed, 56 + size + names, 56, 56 + size, 40, 17, 16, 0, names, size, 0, 0, 0, 0} {
		data = binary.BigEndian.AppendUint32(data, v)
	}
	data = append(data, t.structure...)
	data = binary.BigEndian.AppendUint32(data, 9)
	return append(data, t.names...)
}
