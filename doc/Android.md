# Android 17 RISC-V

这里使用社区构建的 [Cuttlefish RISC-V 手机镜像 v1.3.1](https://github.com/monkey-jsun/aosp-cuttlefish-riscv64/blob/main/README.md)。客机报告 Android 17、API 37、riscv64。该流程只适用于下方固定版本的 AOSP 开发镜像，不能直接使用手机厂商的刷机包、ARM 镜像或 GSI。

如果 `vms/android` 已有 `config.json` 和 `system.img`，直接[启动](#启动)。下面的制盘步骤仅用于新机器。

## 创建独立虚拟机

在项目根目录操作。制盘使用 Ubuntu 或 WSL，需要 Python 3.10+、curl、fdisk（提供 sfdisk）、e2fsprogs 和[固件准备脚本](../tools/prepare-uboot.sh)的依赖。给虚拟机目录至少预留 18 GiB 可用空间，另给临时目录预留约 1.5 GiB。

```sh
bash tools/prepare-uboot.sh --firmware-only
python3 tools/prepare-android.py vms/android
```

脚本默认在 `images/` 查找 `aosp_cf_riscv64_phone_js-img-v1.3.1.zip`，找不到时下载并校验后保留，供下一台机器复用。也可以提前下载 [v1.3.1 ZIP](https://github.com/monkey-jsun/aosp-cuttlefish-riscv64-addons/releases/download/v1.3.1/aosp_cf_riscv64_phone_js-img-v1.3.1.zip)，将路径放在虚拟机目录之后。两种方式都会核对整包 SHA-256，目标目录已存在时停止。

```sh
python3 tools/prepare-android.py vms/android images/aosp_cf_riscv64_phone_js-img-v1.3.1.zip
```

## 启动

在 Windows PowerShell 或 Linux 终端运行，后续每次开机都用同一条命令。

```sh
go run . vms/android
```

[制盘脚本](../tools/prepare-android.py)生成的 `config.json` 默认使用 1 个 hart、3072 MiB 内存、amd64 JIT、360×640 竖屏、15 Hz 客机显示模式和单点触控。其他宿主架构可用 `-jit=false` 选择解释器。打开终端输出的[本机控制台链接](图形与声音.md)。U-Boot 和内核日志先在终端显示，启动动画默认关闭。首次开机要初始化数据、扫描应用和编译部分代码，看到串口提示符时桌面可能还没准备好。

在串口按回车进入 Android 的 `shell` 用户，可分别查看版本、系统启动完成标志和前台窗口。第二条输出 `1` 表示框架已发出启动完成信号。

```sh
getprop ro.build.version.release
getprop sys.boot_completed
dumpsys window | grep mCurrentFocus
```

启动后在浏览器的锁屏画面上按住鼠标左键向上拖动。出现 `Phone is starting…` 时继续等待，直到 [Launcher 显示应用图标](screens/android.png)。需要唤醒屏幕时，可在串口执行 `input keyevent KEYCODE_WAKEUP`。

这套开发镜像默认尝试初始化超宽带无线设备（UWB），当前机器没有这种无线电。初始化失败可能令系统收集一份很大的诊断报告。若不使用 UWB，可在 Android 串口执行一次下列命令，关机后设置保存在本机数据盘。出现 `Can't find service: uwb` 时说明启动还没到这一步。已经开始的报告仍需等待结束。

```sh
cmd uwb disable-uwb
cmd uwb status
```

这两条命令分别调用 [Android 的 UWB 开关](https://android.googlesource.com/platform/packages/modules/Uwb/+/7c9e03046ff41cc28cf794cc2eda306fbc40279e/service/java/com/android/server/uwb/UwbShellCommand.java#1609)和查询当前状态。即使设备初始化失败也可能显示 disabled，仍应执行第一条以[保存设置](https://android.googlesource.com/platform/packages/modules/Uwb/+/7c9e03046ff41cc28cf794cc2eda306fbc40279e/service/java/com/android/server/uwb/UwbServiceImpl.java#519)。

镜像还会尝试启用蓝牙。这台虚拟机没有蓝牙控制器，出现蓝牙服务反复启动或报错时，可在串口执行 `cmd bluetooth_manager disable`，用 `dumpsys bluetooth_manager | head -2` 检查是否已关闭。

建议保留默认的动画缩放。如果关机前把三项动画缩放都设为 0，再次开机时可能要等待 [WindowManager 的开屏超时](https://android.googlesource.com/platform/frameworks/base/+/refs/heads/main/services/core/java/com/android/server/wm/WindowManagerService.java#3866)。本脚本将开发镜像的硬件超时倍率设为 6，在这个场景下实测等待约 180 秒客机时间。遇到此问题可恢复缩放，再正常关机。

```sh
settings put global window_animation_scale 1
settings put global transition_animation_scale 1
settings put global animator_duration_scale 1
```

关机时在 Android 串口执行 `reboot -p`，等模拟器退出。系统盘存放在虚拟机目录的 `system.img`，每次启动都会保留上次写入的数据。

## 设备和引导

- OpenSBI → U-Boot → 硬盘首分区的 `extlinux/extlinux.conf` → Android GKI 和初始内存盘 → Android init。内核取自 ZIP 内的 `boot.img`，初始内存盘由 `vendor_boot.img`、`init_boot.img` 和 Linux bootconfig 组成。
- 使用 GPT、A 槽、`super` 动态分区和 F2FS 数据分区。新建机器时按 [Cuttlefish 的分区定义](https://android.googlesource.com/device/google/cuttlefish/+/283645aacf6cdb56cc31a9362f54d412dbc132a1/host/commands/assemble_cvd/disk/factory_reset_protected.cc)预留 1 MiB `frp` 分区，由 Android 管理。保留原镜像的 vbmeta 和 dm-verity。引导路径未建立硬件信任根，也未实现 A/B 更新。
- `pci: true` 让镜像内的 VirtIO PCI 驱动找到磁盘和外设。`console_ports: 20` 对应此版本的多端口控制台，`android_sensors: true` 通过 hvc18、hvc19 与传感器 HAL 通信，模拟竖直静止的加速度计。保留这三个设置。
- `isolated_nics` 提供两张不向外传输的网卡。该镜像会重命名第一张网卡，[Thread 服务](https://android.googlesource.com/platform/hardware/interfaces/+/0162af698935100a590b7359581ac8b1b80693e5/threadnetwork/aidl/default/main.cpp#51)会在第二张网卡上初始化本地通信。没有模拟实际无线收发。
- 图形使用镜像自带的 minigbm、[ranchu 合成器](https://android.googlesource.com/device/generic/goldfish/+/296e55aa0244e8929e393e00e34471fef2a5d662/hals/hwc3/Device.cpp#95)和软件渲染。关机后可调整 `display.width`、`height`、`mode_hz` 和 `refresh_hz`。前两项配置分辨率，后两项分别控制报告给客机的刷新率和浏览器收帧上限。调高分辨率会增加客机绘制开销。此镜像的界面密度还受制盘时的 `androidboot.lcd_density=160` 影响。
- 声音通过 VirtIO Sound 与[本机控制台](图形与声音.md)交换。默认只提供播放流。需要录音时，关机后设置 `"sound": {"microphone": true}`。重启后还要在网页上开启麦克风、允许浏览器采集，并在 Android 里授予相应应用录音权限。制盘脚本沿用 [AOSP 的音频输入路径](https://android.googlesource.com/platform/hardware/interfaces/+/0162af698935100a590b7359581ac8b1b80693e5/audio/aidl/default/primary/StreamPrimary.cpp#198)，不强制启用模拟音源。
- 这套开发环境默认没有外网。使用镜像自带的软件安全服务，没有真实基带、蜂窝连接、相机、蓝牙或 Google Play 服务。请使用测试数据。

## 验证情况

- 已验证 Android 17、API 37、riscv64、Linux 6.19.0，Ranchu 和 SurfaceFlinger 读取到 360×640、15 Hz。串口可查看启动完成信号。通过浏览器上滑解锁、进入 Launcher、点按 Gallery，前台窗口切换到 GalleryActivity 并显示相册。
- 在 i5-14600KF、Windows、单 hart、JIT、360×640 下，从启动进程到 `sys.boot_completed=1`，两次从新盘启动分别约用 38 分钟和 47 分钟，已经初始化的机器两次启动分别约用 17 分钟和 20 分钟。主机并发负载和分配的物理核心不同，这些时间仅供估算。上滑解锁后首次加载桌面和应用还需额外等待。关闭窗口、过渡和动画程序缩放后，两次从桌面重新打开已加载的 Gallery 分别约用 16 秒和 14 秒。以上均为宿主耗时。浏览器负责显示画面，Android 内的 3D 运算仍由客机软件完成。
- 已从 Android 应用通过 `AudioTrack` 播放 48 kHz 双声道合成音，在控制台连接收到 40 个音频包，其中包含 70,656 个非零采样值。
- 已用浏览器生成的 1 kHz 测试音验证录音。Android 应用通过 `AudioRecord` 分别以 16、44.1、48 kHz 单声道和 48 kHz 双声道采集一秒，收到 16,000、44,100、48,000 和 96,000 个采样值，峰值分别为 1,675、1,699、1,699 和 1,699。断开浏览器音源后，16 kHz 单声道与 48 kHz 双声道对照均为全零。测试中没有启用宿主的实体麦克风。客机繁忙时录音有静音片段，不能保证实时连续。
- 此版镜像加载蓝牙串口和 802.15.4 模块时报告缺少 `pwrseq`、`crc_ccitt` 等内核符号，`vendor.dlkm_loader` 会退出。Cuttlefish 的 `GceEventReporter` 也可能因等待蓝牙报告超时。可用上面的系统属性和前台窗口判断 Android 及桌面的状态，已验证缺少这些模块时仍能使用图形和触控。
