# 镜像目录

这里存放制盘材料。**已有系统开机只需要 `vms/<名称>/` 里的文件**，无需挂载这些镜像。脚本从项目根目录运行，首次使用请先[准备固件](../README.md#创建第一台机器)。

| 文件 | 来源与用途 |
| --- | --- |
| `ubuntu-22.04.5-live-server-riscv64.img.gz` | [Ubuntu 官方下载](https://cdimage.ubuntu.com/releases/jammy/release/ubuntu-22.04.5-live-server-riscv64.img.gz)，用 [SHA256SUMS](SHA256SUMS) 校验 |
| `jammy-live-server-riscv64.raw` | 上一文件的解压结果，作为只读安装盘交给 [Ubuntu 安装程序](../doc/Ubuntu启动.md#安装-ubuntu) |
| `debian-13-nocloud-riscv64-20261217-2695.tar.xz` | [Debian 官方 NoCloud 云盘](https://cloud.debian.org/images/cloud/trixie/20261217-2695/debian-13-nocloud-riscv64-20261217-2695.tar.xz)，[制盘脚本](../tools/prepare-debian.sh)校验 SHA-512，提取 `disk.raw` 生成系统盘 |
| `aosp_cf_riscv64_phone_js-img-v1.3.1.zip` | [Android 17 社区构建](https://github.com/monkey-jsun/aosp-cuttlefish-riscv64-addons/releases/download/v1.3.1/aosp_cf_riscv64_phone_js-img-v1.3.1.zip)，[制盘脚本](../tools/prepare-android.py)校验 SHA-256 并组装 GPT 系统盘 |
| `ubuntu-desktop.img`、`debian-desktop.img` | 从对应发行版的签名仓库制作的 Xfce 离线软件包盘。只能在已安装的 Linux 中使用，不能单独启动 |

## 如何复用

默认制盘时，脚本优先读取本目录中版本匹配的文件，缺少时才下载。Debian 和 Android 也可以在命令末尾指定本地压缩包，原文件保持不变。只使用自己生成或来源可信的镜像。

桌面制盘脚本会把安装盘复制为机器目录里的 `desktop.img`。按 [Ubuntu](../doc/Ubuntu桌面.md) 或 [Debian](../doc/Debian.md#安装桌面) 指南完成安装，关机并从 `config.json` 移除该盘后，可删除机器内的这份副本。保留 `system.img`，系统和个人数据都在里面。

如果 APT 提示仓库索引过期，先把本目录中对应的 `*-desktop.img` 和机器里的 `desktop.img` 另存，再运行对应的命令重新制作。已安装好的桌面可照常使用。

```sh
bash tools/prepare-desktop.sh vms/ubuntu-desktop
bash tools/prepare-desktop.sh --debian vms/debian-desktop
```
