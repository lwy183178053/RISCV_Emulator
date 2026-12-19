# RISCV_Emulator

用 Go 实现的单核 RV64GC 模拟器，支持 OpenSBI、Sv39、串口和 VirtIO 磁盘。

## 启动 Ubuntu 22.04.5

在项目根目录执行 `go run . -ubuntu`，约半分钟后进入 Bash。直接运行 `go run .` 显示参数帮助。初次从 Git 克隆后需要[准备固件、内核和系统盘](doc/Ubuntu启动.md#准备启动材料)。

| 命令 | 启动方式 | 关机 |
| --- | --- | --- |
| `go run . -ubuntu` | 快速进入 Bash，默认只读 | `exit` |
| `go run . -ubuntu -rw` | 快速进入 Bash，可保存文件 | `exit` |
| `go run . -ubuntu -systemd` | 启动多用户服务，**读写系统盘** | `poweroff` |

两种启动方式都提供免密码的本地 root 控制台。当前没有网卡或图形桌面。可用 `-disk` 指定系统盘副本，避免同时写入同一个文件。

## 分段检查启动过程

- `go run . -sbi` 只运行 OpenSBI，在准备进入 Linux 的 S 模式时停止。
- `go run . -kernel images/ubuntu-Image -initrd images/busybox.cpio` 启动 Linux 和内存中的 BusyBox，方便单独排查内核与驱动问题。输入 `exit` 关机。

## 阅读与验证

[开发计划与代码索引](doc/开发计划.md) · [指令编码与手册](doc/工具链与指令速查.md) · [Ubuntu 启动与总线](doc/Ubuntu启动.md)

`go test ./...` 和 `go vet ./...` 不需要镜像。下列测试需要本地启动文件，第二项使用临时磁盘副本检查 systemd 与重启后的文件持久化。

```powershell
go test -tags integration -count=1 -v .
go test -tags systemd -run '^TestSystemd$' -timeout 1h -count=1 -v .
```
