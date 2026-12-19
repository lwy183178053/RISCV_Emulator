# RISCV_Emulator

用 Go 编写的单 hart RV64GC 解释器。可以单步观察裸机程序，也可以在串口中运行 Ubuntu Server 22.04.5 的 RISC-V 版本。

## 从这里开始

在项目根目录使用 Go 1.27.1 运行。第一条命令只需要源代码，后面三条需要[准备本地镜像](doc/Ubuntu启动.md#准备启动材料)。

```powershell
go run .
go run . -sbi
go run . -ubuntu
go run . -ubuntu -systemd
```

| 命令 | 作用 | 如何结束 |
| --- | --- | --- |
| `go run .` | 执行三条整数指令，得到 x3 = 30 | 自动停止 |
| `go run . -sbi` | 观察 OpenSBI 检测设备和进入 S 模式 | 停在 `0x80200000` |
| `go run . -ubuntu` | Ubuntu 快速启动，默认只读，直接进入 Bash | 输入 `exit` |
| `go run . -ubuntu -rw` | 同上，可写入系统盘 | 输入 `exit` |
| `go run . -ubuntu -systemd` | **读写系统盘**，启动 systemd 和串口调试 Shell | 输入 `poweroff` |

在本机，快速模式约半分钟就能输入命令。首次启动 systemd 约 14 分钟后服务全部就绪，控制台会提前出现。两种模式都提供免密码的本地 root 控制台，供学习使用。暂未实现虚拟网卡和图形界面。磁盘、内核及固件不进 Git。运行阶段使用本项目的 Go 模拟器，不依赖 QEMU 或 WSL。

## 换台电脑运行

如果已有本地便携包 `build/MyRV64-Ubuntu-22.04.5.zip`，先完整解压，进入 `MyRV64` 目录。Windows x64 运行 `.\rv.exe -ubuntu`。Linux x86-64 先执行 `chmod +x rv-linux-amd64`，再运行 `./rv-linux-amd64 -ubuntu`。包内的 `README.txt` 列出了实验命令。

也可以在项目根目录运行 `go build -o build/rv.exe .`，把生成的 Windows 程序和[三个启动文件](doc/Ubuntu启动.md#在另一台电脑上运行)复制到一起。目标电脑无需安装 Go。

## 阅读与验证

- [开发计划和代码索引](doc/开发计划.md)
- [从三条指令开始](doc/工具链与指令速查.md)
- [总线、内存布局、Ubuntu 和无盘启动](doc/Ubuntu启动.md)

```powershell
go test ./...
go vet ./...
go test -tags integration -count=1 -v .
```

前两条无需镜像。最后一条命令先用只读盘启动 Ubuntu，在串口运行命令并关机，再用 BusyBox 和两块临时盘检查读写权限。只准备了 Ubuntu 时，可在最后一条命令中加入 `-run '^TestUbuntu$'`。

要验证 systemd 和重启后的文件持久化，可单独运行下面的慢速测试。它会复制 2 GiB 系统盘到临时目录，测试结束后清理副本。

```powershell
go test -tags systemd -run '^TestSystemd$' -timeout 1h -count=1 -v .
```
