package fdt

import (
	"encoding/binary"
	"testing"
)

// 最小树同时含 32 位整数和字符串，便于检查大小端和四字节补齐。
func TestTree(t *testing.T) {
	var tree Tree
	tree.Begin("")
	tree.Cells("reg", 0x12345678)
	tree.String("model", "A")
	tree.End()
	blob := tree.Bytes()
	word := func(offset int) uint32 { return binary.BigEndian.Uint32(blob[offset:]) }
	if word(0) != 0xd00dfeed || int(word(4)) != len(blob) || word(16) != 40 || word(20) != 17 {
		t.Fatal("DTB 头不正确")
	}
	structure, names := int(word(8)), int(word(12))
	if structure != 56 || names != structure+int(word(36)) || names+int(word(32)) != len(blob) ||
		string(blob[names:]) != "reg\x00model\x00" {
		t.Fatal("结构块或字符串表位置错误")
	}
	// BEGIN_NODE, PROP reg, PROP model, END_NODE, END
	for i, want := range []uint32{1, 0, 3, 4, 0, 0x12345678, 3, 2, 4, 0x41000000, 2, 9} {
		if got := word(structure + 4*i); got != want {
			t.Fatalf("结构块第 %d 个字为 %#x，期望 %#x", i, got, want)
		}
	}
}
