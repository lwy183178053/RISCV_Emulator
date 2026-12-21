#!/usr/bin/env python3
"""在 Linux / WSL 上将指定版本的 Cuttlefish Android 17 镜像装到新虚拟盘。"""

import argparse
from contextlib import contextmanager
import hashlib
import json
from pathlib import Path
import shutil
import struct
import subprocess
import tempfile
import zipfile

MIB = 1 << 20
URL = ("https://github.com/monkey-jsun/aosp-cuttlefish-riscv64-addons/releases/download/"
       "v1.3.1/aosp_cf_riscv64_phone_js-img-v1.3.1.zip")
SHA256 = "9d32f79292e75853f2e491ceeac6d68553f85ac67e50dfc69d2ac851356bc0fe"

# 按 MiB 对齐。保留原始 A 槽、动态分区和 AVB 元数据，第一分区供 U-Boot 的 extlinux 读取。
PARTS = [
    ("distro", 128), ("misc", 1), ("metadata", 64),
    ("boot_a", 64), ("init_boot_a", 8), ("vendor_boot_a", 64),
    ("vbmeta_a", 1), ("vbmeta_system_a", 1), ("vbmeta_system_dlkm_a", 1),
    ("vbmeta_vendor_dlkm_a", 1), ("super", 8192), ("userdata", 8192),
    ("frp", 1),  # Cuttlefish 首次创建 1 MiB 持久分区，交给 Android 初始化
]

# 选择镜像自带的客机软件 HAL 和 F2FS。校验摘要由 AOSP avbtool
# calculate_vbmeta_digest --image vbmeta.img --hash_algorithm sha256 得到，仅适用上述 ZIP。
BOOTCONFIG = b"""
androidboot.console=ttyS0
androidboot.serialconsole=1
androidboot.slot_suffix=_a
androidboot.boot_devices=soc/30000000.pci
androidboot.fstab_suffix=cf.f2fs.hctr2
androidboot.serialno=MYRV640001
androidboot.lcd_density=160
androidboot.hw_timeout_multiplier=6
androidboot.enable_bootanimation=0
androidboot.setupwizard_mode=DISABLED
androidboot.hardware.gralloc=minigbm
androidboot.hardware.hwcomposer=ranchu
androidboot.hardware.hwcomposer.display_finder_mode=drm
androidboot.hardware.hwcomposer.display_framebuffer_format=rgba
androidboot.hardware.egl=angle
androidboot.hardware.vulkan=pastel
androidboot.cpuvulkan.version=4202496
androidboot.opengles.version=196609
androidboot.hypervisor.vm.supported=0
androidboot.hypervisor.protected_vm.supported=0
androidboot.force_normal_boot=1
androidboot.openthread_node_id=1
androidboot.modem_simulator_ports=9600
androidboot.vsock_lights_port=6900
androidboot.vsock_lights_cid=1
androidboot.vbmeta.hash_alg=sha256
androidboot.vbmeta.size=22912
androidboot.vbmeta.digest=b1dc7f29de1de76edb1da889db80ea58d593e69d952adcb22a68646e5e4534bf
androidboot.vbmeta.avb_version=1.3
androidboot.veritymode=enforcing
androidboot.vendor.apex.com.android.hardware.keymint=com.android.hardware.keymint.rust_nonsecure
androidboot.vendor.apex.com.android.hardware.gatekeeper=com.android.hardware.gatekeeper.nonsecure
androidboot.vendor.apex.com.android.hardware.graphics.composer=com.android.hardware.graphics.composer.ranchu
androidboot.vendor.apex.com.android.hardware.secure_element=com.android.hardware.secure_element
androidboot.vendor.apex.com.android.hardware.weaver=none
androidboot.vendor.apex.com.android.hardware.strongbox=none
androidboot.vendor.apex.com.google.emulated.camera.provider.hal=com.google.emulated.camera.provider.hal
"""


def u32(data, offset):
    return struct.unpack_from("<I", data, offset)[0]


def boot_files(archive, root):
    # boot v4 的内核和通用 ramdisk 在 4 KiB 头后。vendor_boot 使用自己的页大小。
    boot = archive.read("boot.img")
    init = archive.read("init_boot.img")
    vendor = archive.read("vendor_boot.img")
    (root / "Image").write_bytes(boot[4096:4096 + u32(boot, 8)])
    page = u32(vendor, 12)

    def align(size):
        return (size + page - 1) // page * page

    start = align(u32(vendor, 2096))
    size = u32(vendor, 24)
    # vendor ramdisk、DTB、ramdisk 表之后是原始 bootconfig。
    pos = start + align(size) + align(u32(vendor, 2100)) + align(u32(vendor, 2112))
    config = vendor[pos:pos + u32(vendor, 2124)].rstrip(b"\0") + BOOTCONFIG
    config += bytes(-len(config) % 4)
    rd = vendor[start:start + size] + init[4096:4096 + u32(init, 12)]
    trailer = struct.pack("<II", len(config), sum(config)) + b"#BOOTCONFIG\n"
    (root / "initrd").write_bytes(rd + bytes(-len(rd) % 4) + config + trailer)

    args = vendor[28:2076].split(b"\0")[0].decode()
    args += " console=ttyS0,115200 earlycon=uart8250,mmio,0x10000000 loglevel=5 printk.time=1"
    (root / "extlinux").mkdir()
    (root / "extlinux/extlinux.conf").write_text(
        "DEFAULT Android\nLABEL Android\n  LINUX /Image\n  INITRD /initrd\n  APPEND " + args + "\n"
    )


def expand(src, disk, size):
    """直接把 Android sparse 镜像写进 GPT 分区，跳过空洞，无需创建两份 8 GiB 中间文件。"""
    magic, version, _, header, chunk, unit, blocks, count, _ = struct.unpack("<IHHHHIIII", src.read(28))
    if (magic, version, header, chunk, blocks * unit) != (0xED26FF3A, 1, 28, 12, size):
        raise ValueError("Android sparse 镜像版本或容量不符")
    end = disk.tell() + size
    for _ in range(count):
        kind, _, n, total = struct.unpack("<HHII", src.read(12))
        length = n * unit
        if disk.tell() + length > end:
            raise ValueError("镜像块越过分区边界")
        if kind == 0xCAC1 and total == 12 + length:  # RAW
            while length:
                data = src.read(min(4 * MIB, length))
                if not data:
                    raise ValueError("镜像数据不全")
                disk.write(data)
                length -= len(data)
        elif kind == 0xCAC2 and total == 16:  # FILL
            value = src.read(4)
            if value == bytes(4):
                disk.seek(length, 1)
            else:
                while length:
                    size = min(length, 4 * MIB)
                    disk.write(value * (size // 4))
                    length -= size
        elif kind == 0xCAC3 and total == 12:  # DONT_CARE
            disk.seek(length, 1)
        elif kind == 0xCAC4 and total == 16 and not length:
            src.read(4)  # 整包已校验
        else:
            raise ValueError("无法识别的镜像块")
    if disk.tell() != end:
        raise ValueError("分区长度不符")


def prepare(archive, path, work):
    layout = "label: gpt\n"
    for name, mib in PARTS:
        attrs = ', attrs="LegacyBIOSBootable"' if name == "distro" else ""
        layout += f'size={mib * 2048}, type=L, name="{name}"{attrs}\n'
    with path.open("xb") as disk:
        disk.truncate((2 + sum(size for _, size in PARTS)) * MIB)
    subprocess.run(["sfdisk", "-q", "--no-reread", path], input=layout.encode(), check=True)

    root = work / "boot"
    root.mkdir()
    boot_files(archive, root)
    with path.open("r+b") as disk:
        start = MIB
        for name, mib in PARTS:
            disk.seek(start)
            start += mib * MIB
            if name in ("misc", "frp"):
                continue
            if name in ("distro", "metadata"):
                fs = work / name
                cmd = ["mkfs.ext4", "-q", "-F", "-L", name]
                if name == "distro":
                    cmd += ["-O", "^64bit,^metadata_csum", "-d", root]
                subprocess.run(cmd + [fs, f"{mib}M"], check=True)
                with fs.open("rb") as src:
                    shutil.copyfileobj(src, disk, 4 * MIB)
                continue
            with archive.open(name.removesuffix("_a") + ".img") as src:
                if name in ("super", "userdata"):
                    expand(src, disk, mib * MIB)
                else:
                    shutil.copyfileobj(src, disk, 4 * MIB)
                if disk.tell() > start:
                    raise ValueError(f"{name} 超出分区")


@contextmanager
def open_image(path):
    """校验后才将下载的 ZIP 放入 images，显式指定的本地文件只读。"""
    cache = Path(__file__).resolve().parents[1] / "images" / URL.rsplit("/", 1)[1]
    download = path is None and not cache.exists()
    if download:
        cache.parent.mkdir(exist_ok=True)
        source = tempfile.NamedTemporaryFile(dir=cache.parent, suffix=".part")
    else:
        source = (path or cache).open("rb")
    with source as raw:
        if download:
            subprocess.run(["curl", "-fL", "--retry", "3", URL, "-o", raw.name], check=True)
        digest = hashlib.sha256()
        while data := raw.read(4 * MIB):
            digest.update(data)
        if digest.hexdigest() != SHA256:
            raise SystemExit("Android ZIP 的 SHA-256 不匹配，请检查镜像版本")
        if download:
            cache.hardlink_to(raw.name)
        with zipfile.ZipFile(raw) as archive:
            yield archive


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("vm", type=Path, help="新虚拟机目录")
    parser.add_argument("archive", nargs="?", type=Path, help="本地 v1.3.1 ZIP，默认复用或下载到 images")
    args = parser.parse_args()
    vm = args.vm
    if vm.exists() or vm.is_symlink():
        parser.error(f"请选择新目录，已存在 {vm}")
    vm.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as temp, tempfile.TemporaryDirectory(dir=vm.parent) as stage:
        work = Path(temp)
        new = Path(stage) / "vm"
        new.mkdir()
        with open_image(args.archive) as archive:
            prepare(archive, new / "system.img", work)
        config = {
            "cores": 1, "threads_per_core": 1, "memory_mib": 3072,
            "jit": True, "pci": True, "console_ports": 20, "android_sensors": True,
            "isolated_nics": ["02:aa:6e:cf:2a:01", "02:aa:6e:cf:2a:02"],
            "display": {"gpu": "virtio-gpu", "renderer": "webgl2", "width": 360, "height": 640, "mode_hz": 15,
                        "refresh_hz": 24, "touchscreen": True},
            "sound": {"microphone": False}, "disks": [{"file": "system.img"}],
        }
        (new / "config.json").write_text(json.dumps(config, indent=2) + "\n")
        new.rename(vm)
    print(f"已创建虚拟机，可执行 go run . \"{vm}\"")


if __name__ == "__main__":
    main()
