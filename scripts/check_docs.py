#!/usr/bin/env python3
"""README 事实数字校验。

为什么需要它：README 里的模块数、接口数、页面数此前靠人手同步，已经漂移成
互相矛盾（同一份文档里同时写着 16 / 25 个模块、159 / 228 条接口）。数字只要
靠人记，就一定会过期；过期之后读者不再相信文档里的任何数字。

做法：README 里用 <!-- stats:begin --> 包住一张固定格式的表，本脚本从代码
事实重新计算每一项并逐行比对，不一致即非零退出。要改数字，先改代码，再按
脚本输出的实际值更新 README。
"""
from __future__ import annotations

import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
README = ROOT / "README.md"
SNAPSHOT = ROOT / "test" / "testdata" / "policy.snapshot.json"

BEGIN = "<!-- stats:begin -->"
END = "<!-- stats:end -->"

# README 表格里的指标名 → 事实来源键
KEYS = {
    "可装配模块": "modules_all",
    "默认发行版模块": "p_tenon",
    "Base 发行版模块": "p_base",
    "治理面发行版模块": "p_gov",
    "内容发行版模块": "p_content",
    "REST 接口": "api",
    "控制台页面": "pages",
}


def run_modules(cmd_pkg: str, flag: str = "-print-modules") -> list[str]:
    """调用产品入口的模块清单开关，返回该产品实际装配的模块名。

    直接跑命令而不是数 import 行：模块会由依赖图补齐（dict/notice/environment
    来自 system 包内部注册），数导入行的结果与运行时装配数对不上。
    modlist 用 -names，各产品 cmd 用 -print-modules。
    """
    proc = subprocess.run(
        ["go", "run", cmd_pkg, flag],
        cwd=ROOT, capture_output=True, text=True,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"{cmd_pkg} {flag} 失败: {proc.stderr.strip()}")
    return [m for m in proc.stdout.split() if m]


def actual_stats() -> dict[str, int]:
    snapshot = json.loads(SNAPSHOT.read_text(encoding="utf-8"))
    pages = len(list((ROOT / "web" / "src" / "modules").rglob("*.vue")))
    stats = {
        "modules_all": len(run_modules("./cmd/modlist", "-names")),
        "p_tenon": len(run_modules("./cmd/tenon")),
        "p_base": len(run_modules("./cmd/tenon-base")),
        "p_gov": len(run_modules("./cmd/tenon-gov")),
        "p_content": len(run_modules("./cmd/tenon-content")),
        "api": len(snapshot),
        "pages": pages,
    }
    return stats


def declared_stats(text: str) -> dict[str, int]:
    if BEGIN not in text or END not in text:
        raise RuntimeError(f"README 缺少 {BEGIN} / {END} 标记块")
    block = text.split(BEGIN, 1)[1].split(END, 1)[0]
    out: dict[str, int] = {}
    for line in block.splitlines():
        cells = [c.strip() for c in line.strip().strip("|").split("|")]
        if len(cells) != 2 or cells[0] not in KEYS:
            continue
        try:
            out[cells[0]] = int(cells[1].replace(",", ""))
        except ValueError:
            raise RuntimeError(f"README 指标「{cells[0]}」不是整数：{cells[1]}")
    return out


def main() -> int:
    text = README.read_text(encoding="utf-8")
    try:
        declared = declared_stats(text)
        actual = actual_stats()
    except Exception as exc:  # noqa: BLE001 - CLI 场景，直接报错退出
        print(f"校验失败: {exc}", file=sys.stderr)
        return 2

    problems = []
    for label, key in KEYS.items():
        if label not in declared:
            problems.append(f"  README 未声明「{label}」")
            continue
        if declared[label] != actual[key]:
            problems.append(f"  「{label}」README={declared[label]} 实际={actual[key]}")

    if problems:
        print("README 事实数字与代码不一致：", file=sys.stderr)
        print("\n".join(problems), file=sys.stderr)
        print("\n实际值：", file=sys.stderr)
        for label, key in KEYS.items():
            print(f"  {label}: {actual[key]}", file=sys.stderr)
        print("\n请更新 README 的 stats 块后重跑。", file=sys.stderr)
        return 1

    print("README 事实数字与代码一致：" + "、".join(f"{k} {actual[v]}" for k, v in KEYS.items()))
    return 0


if __name__ == "__main__":
    sys.exit(main())
