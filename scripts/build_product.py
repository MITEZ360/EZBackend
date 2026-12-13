#!/usr/bin/env python3
"""串行构建一个发行版二进制。

为什么需要这把锁：四个产品共用 web/dist，而 go build 会把编译那一刻目录里的
内容嵌入二进制。`make -j dist` 下没有锁，A 产品可能嵌入 B 产品的页面，编译、
单测、页面加载都不报错，最后是用户点开某个菜单看到 404。

用 fcntl.flock 而不是 mkdir 锁目录：进程退出（含被 kill）时内核自动释放，
不会留下需要人工清理的脏锁；也不依赖删除权限。

流程固定为"裁前端 → 编译 → 恢复全量"，恢复放在 finally 里，编译失败也不会
把工作区留在裁剪状态。
"""
from __future__ import annotations

import argparse
import fcntl
import os
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


def run(cmd: list[str], **kwargs) -> None:
    print("+", " ".join(cmd), flush=True)
    subprocess.run(cmd, check=True, cwd=ROOT, **kwargs)


def human_size(path: Path) -> str:
    size = path.stat().st_size
    for unit in ("B", "KB", "MB", "GB"):
        if size < 1024 or unit == "GB":
            return f"{size:.1f}{unit}" if unit != "B" else f"{size}B"
        size /= 1024
    return f"{size:.1f}GB"


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--product", required=True, help="发行版目录名，如 base")
    parser.add_argument("--cmd", required=True, help="cmd 目录名，如 tenon-base")
    parser.add_argument("--ldflags", default="", help="传给 go build 的 -ldflags")
    args = parser.parse_args()

    if not (ROOT / "internal" / "distribution" / args.product).is_dir():
        print(f"未知产品 {args.product}", file=sys.stderr)
        return 1

    make = os.environ.get("MAKE", "make")
    bindir = ROOT / "bin"
    output = bindir / args.cmd
    lock_path = ROOT / "web" / ".build.lock"

    # 锁文件随进程退出自动释放；不写 pid、不做清理，避免脏锁。
    fd = os.open(lock_path, os.O_CREAT | os.O_RDWR, 0o644)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX)
        try:
            run([make, "--no-print-directory", "web", f"PRODUCT={args.cmd}"])
            bindir.mkdir(parents=True, exist_ok=True)
            build = ["go", "build", "-trimpath"]
            if args.ldflags:
                build += ["-ldflags", args.ldflags]
            build += ["-o", str(output), f"./cmd/{args.cmd}"]
            env = {**os.environ, "CGO_ENABLED": "0"}
            run(build, env=env)
            print(f"已生成 {output.relative_to(ROOT)}  {human_size(output)}", flush=True)
        finally:
            # 不管编译成败都把共用目录恢复成全量，避免下一个人 make run 拿到裁剪产物。
            run([make, "--no-print-directory", "web"], stdout=subprocess.DEVNULL)
            print("web/dist 已恢复为全量前端", flush=True)
    finally:
        os.close(fd)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
