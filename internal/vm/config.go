package vm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

// 每台虚拟机有自己的配置、固件和磁盘。路径都相对于该机目录。
type config struct {
	Model          string   `json:"model"`
	Cores          int      `json:"cores"`
	ThreadsPerCore int      `json:"threads_per_core"`
	MemoryMiB      int      `json:"memory_mib"`
	OpenSBI        string   `json:"opensbi"`
	UBoot          string   `json:"uboot"`
	Network        *network `json:"network,omitempty"`
	Disks          []disk   `json:"disks"`
}

type disk struct {
	File     string `json:"file"`
	SizeGiB  int64  `json:"size_gib,omitempty"` // 只在新建时使用
	ReadOnly bool   `json:"read_only,omitempty"`
}

func loadConfig(dir *os.Root) (config, error) {
	cfg := config{
		Model: "MyRV64", Cores: 1, ThreadsPerCore: 1, MemoryMiB: 4096,
		OpenSBI: "fw_dynamic.bin", UBoot: "u-boot.bin",
		Disks: []disk{{File: "system.img", SizeGiB: 16}},
	}
	data, err := readSmall(dir, "config.json")
	if os.IsNotExist(err) {
		cfg.Network = newNetwork()
		data, _ = json.MarshalIndent(cfg, "", "  ")
		return cfg, writeNew(dir, "config.json", append(data, '\n'))
	}
	if err != nil {
		return cfg, err
	}

	// 配置项拼错时直接提示，避免悄悄用默认磁盘。
	cfg.Disks = nil
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("config.json 解析失败，%w", err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return cfg, fmt.Errorf("config.json 只能包含一台机器的配置")
	}
	if cfg.Model == "" || cfg.OpenSBI == "" || cfg.UBoot == "" {
		return cfg, fmt.Errorf("型号和固件文件名不能为空")
	}
	if cfg.Cores < 1 || cfg.ThreadsPerCore < 1 || cfg.Cores > machine.MaxHarts/cfg.ThreadsPerCore {
		return cfg, fmt.Errorf("cores 和 threads_per_core 必须是正整数，乘积不能超过 %d", machine.MaxHarts)
	}
	if cfg.MemoryMiB < 64 || cfg.MemoryMiB > 65536 {
		return cfg, fmt.Errorf("memory_mib 应在 64 到 65536 之间")
	}
	if len(cfg.Disks) == 0 || cfg.Disks[0].ReadOnly {
		return cfg, fmt.Errorf("disks 第一项必须是可写系统盘")
	}
	for _, d := range cfg.Disks {
		if !filepath.IsLocal(d.File) {
			return cfg, fmt.Errorf("磁盘文件 %q 必须使用虚拟机目录内的相对路径", d.File)
		}
	}
	return cfg, nil
}

// 配置和固件只需几 MiB，避免误把整块虚拟硬盘读进内存。
func readSmall(dir *os.Root, name string) ([]byte, error) {
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if len(data) > limit {
		return nil, fmt.Errorf("%s 大于 16 MiB，请检查配置和固件路径", name)
	}
	return data, err
}

// 首次使用时复制固件。之后只需带走虚拟机目录，更新模板不影响已有机器。
func firmware(dir *os.Root, name string) ([]byte, error) {
	data, err := readSmall(dir, name)
	if !os.IsNotExist(err) || (name != "fw_dynamic.bin" && name != "u-boot.bin") {
		return data, err
	}
	data, err = os.ReadFile(filepath.Join("firmware", name))
	if err != nil {
		return nil, fmt.Errorf("请先运行 tools/prepare-uboot.sh，%w", err)
	}
	return data, writeNew(dir, name, data)
}

// 只创建缺失的文件，不覆盖用户编辑过的内容。
func writeNew(dir *os.Root, name string, data []byte) error {
	f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		dir.Remove(name)
	}
	return err
}
