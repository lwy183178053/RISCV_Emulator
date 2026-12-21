package vm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
	"github.com/lwy183178053/RISCV_Emulator/internal/virtio"
)

const (
	defaultSBI   = "fw_dynamic.bin"
	defaultUBoot = "u-boot.bin"
)

// 每台虚拟机有自己的配置、固件和磁盘。路径都相对于该机目录。
type config struct {
	Model          string   `json:"model"`
	Cores          int      `json:"cores"`
	ThreadsPerCore int      `json:"threads_per_core"`
	Svade          bool     `json:"svade"`
	JIT            bool     `json:"jit"`
	PCI            bool     `json:"pci,omitempty"`
	ConsolePorts   int      `json:"console_ports,omitempty"`
	AndroidSensors bool     `json:"android_sensors,omitempty"`
	MemoryMiB      int      `json:"memory_mib"`
	OpenSBI        string   `json:"opensbi"`
	UBoot          string   `json:"uboot"`
	Network        *network `json:"network,omitempty"`
	IsolatedNICs   []string `json:"isolated_nics,omitempty"`
	Display        *monitor `json:"display,omitempty"`
	Sound          *audio   `json:"sound,omitempty"`
	Disks          []disk   `json:"disks"`
}

// 不设置 display 或 sound 时，主板不接入相应的设备。
type monitor struct {
	GPU         string `json:"gpu"`
	Renderer    string `json:"renderer,omitempty"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	ModeHz      int    `json:"mode_hz,omitempty"`
	RefreshHz   int    `json:"refresh_hz"`
	Touchscreen bool   `json:"touchscreen,omitempty"`
}

type audio struct {
	Microphone bool `json:"microphone"`
}

type disk struct {
	File     string `json:"file"`
	SizeGiB  int64  `json:"size_gib,omitempty"` // 只在新建时使用
	ReadOnly bool   `json:"read_only,omitempty"`
}

func loadConfig(dir *os.Root) (config, error) {
	cfg := config{
		Model: machine.DefaultModel, Cores: 1, ThreadsPerCore: 1, MemoryMiB: 4096,
		OpenSBI: defaultSBI, UBoot: defaultUBoot, Svade: true,
	}
	data, err := readSmall(dir, "config.json")
	if os.IsNotExist(err) {
		// 只有新机器才自动配盘和网卡，不向已有配置补装设备。
		cfg.Disks = []disk{{File: "system.img", SizeGiB: 16}}
		cfg.Network = newNetwork()
		data, err = json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			return cfg, err
		}
		return cfg, writeNew(dir, "config.json", append(data, '\n'))
	}
	if err != nil {
		return cfg, err
	}

	// 配置项拼错时直接提示，避免悄悄用默认磁盘。
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("config.json 解析失败，%w", err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return cfg, fmt.Errorf("config.json 只能包含一台机器的配置")
	}
	if cfg.Model == "" || !filepath.IsLocal(cfg.OpenSBI) || !filepath.IsLocal(cfg.UBoot) {
		return cfg, fmt.Errorf("型号不能为空，固件必须使用虚拟机目录内的相对路径")
	}
	if cfg.Cores < 1 || cfg.ThreadsPerCore < 1 || cfg.Cores > machine.MaxHarts/cfg.ThreadsPerCore {
		return cfg, fmt.Errorf("cores 和 threads_per_core 必须是正整数，乘积不能超过 %d", machine.MaxHarts)
	}
	if cfg.MemoryMiB < 64 || cfg.MemoryMiB > 65536 {
		return cfg, fmt.Errorf("memory_mib 应在 64 到 65536 之间")
	}
	if cfg.ConsolePorts < 0 || cfg.ConsolePorts > virtio.MaxConsolePorts {
		return cfg, fmt.Errorf("console_ports 应在 0 到 %d 之间", virtio.MaxConsolePorts)
	}
	if cfg.AndroidSensors && cfg.ConsolePorts < 20 {
		return cfg, fmt.Errorf("android_sensors 使用 hvc18 和 hvc19，需要设置 console_ports 为 20")
	}
	if d := cfg.Display; d != nil {
		if d.GPU == "" {
			d.GPU = "virtio-gpu"
		}
		if d.Width == 0 && d.Height == 0 {
			d.Width, d.Height = 1280, 720
		}
		if d.RefreshHz == 0 {
			d.RefreshHz = 30
		}
		if d.GPU != "virtio-gpu" {
			return cfg, fmt.Errorf("display.gpu 目前支持 virtio-gpu")
		}
		if d.Renderer != "" && d.Renderer != "webgl2" && d.Renderer != "canvas2d" {
			return cfg, fmt.Errorf("display.renderer 应为 webgl2 或 canvas2d")
		}
		if d.Width < 320 || d.Width > 4096 || d.Height < 200 || d.Height > 4096 || d.RefreshHz < 1 || d.RefreshHz > 120 {
			return cfg, fmt.Errorf("display 分辨率范围为 320×200 到 4096×4096，refresh_hz 为 1 到 120")
		}
		if d.ModeHz < 0 || d.ModeHz > 120 {
			return cfg, fmt.Errorf("display.mode_hz 为 1 到 120，0 表示默认 60 Hz")
		}
	}
	if len(cfg.Disks) == 0 || cfg.Disks[0].ReadOnly {
		return cfg, fmt.Errorf("disks 第一项必须是可写系统盘")
	}
	for i, d := range cfg.Disks {
		if !filepath.IsLocal(d.File) {
			return cfg, fmt.Errorf("disks[%d].file 必须使用虚拟机目录内的相对路径", i)
		}
		if d.SizeGiB < 0 || d.SizeGiB >= 1<<33 {
			return cfg, fmt.Errorf("disks[%d].size_gib 超出有效范围", i)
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
	if !os.IsNotExist(err) || (name != defaultSBI && name != defaultUBoot) {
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
