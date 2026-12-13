#!/usr/bin/env python3
"""覆盖率棘轮门禁。

目的不是「追求一个漂亮的百分比」，而是防止覆盖率在后续提交里悄悄往下掉。
做法：把当前总覆盖率记成基线，之后每次必须 ≥ 基线 - 容忍度；提升时可以
顺手抬高基线，下降则直接失败并要求说明原因。

为什么用棘轮而不是固定阈值：固定阈值（比如「必须 60%」）对一个已有 45% 的
项目只会长期红着被忽略；棘轮只需要「不比上次差」，每次都能执行。
"""
from __future__ import annotations

import json
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
# 只用单元测试的 profile：`make cover` 产出的含集成口径数字更高，两个口径
# 混在同一文件里会让棘轮时高时低。基线永远对应单元测试口径。
PROFILE = ROOT / "coverage.unit.out"
BASELINE = ROOT / "coverage.baseline.json"

# 容忍度：随机波动、用例增删都可能带来零点几个百分点的抖动，不该因此红灯。
TOLERANCE = 0.3


def read_profile(path: Path) -> tuple[int, int]:
    """统计总语句数与已覆盖语句数。

    必须按 block 去重取最大命中数：-coverpkg 模式下每个测试包执行时都会为
    全部被 instrument 的包写一份记录，同一个 block 会出现多次（计数不同）。
    直接累加会把总数放大几十倍，得出 1% 这种荒谬结果。
    """
    blocks: dict[tuple[str, int, int], tuple[int, int]] = {}
    with path.open(encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if not line or line.startswith("mode:"):
                continue
            # 格式：path/file.go:startLine.startCol,endLine.endCol numStmts count
            parts = line.rsplit(" ", 2)
            if len(parts) != 3:
                continue
            loc, stmts_s, count_s = parts
            try:
                stmts, count = int(stmts_s), int(count_s)
                _, _, coords = loc.partition(":")
                start_s, _, end_s = coords.partition(",")
            except ValueError:
                continue
            key = (loc.split(":", 1)[0], start_s, end_s)
            prev = blocks.get(key)
            if prev is None or count > prev[1]:
                blocks[key] = (stmts, count)

    total = sum(b[0] for b in blocks.values())
    covered = sum(b[0] for b in blocks.values() if b[1] > 0)
    return covered, total


def main() -> int:
    if not PROFILE.exists():
        print("缺少 coverage.unit.out：先跑 make cover-unit（或 make verify-full）", file=sys.stderr)
        return 2

    covered, total = read_profile(PROFILE)
    if total == 0:
        print("coverage.unit.out 里没有语句记录，无法计算覆盖率", file=sys.stderr)
        return 2
    current = 100.0 * covered / total

    if not BASELINE.exists():
        BASELINE.write_text(
            json.dumps({"total": round(current, 2), "note": "由 make check-coverage 首次生成"}, ensure_ascii=False, indent=2) + "\n",
            encoding="utf-8",
        )
        print(f"已建立覆盖率基线：{current:.1f}%（{covered}/{total}）")
        return 0

    baseline = json.loads(BASELINE.read_text(encoding="utf-8"))
    floor = float(baseline.get("total", 0)) - TOLERANCE

    if current < floor:
        print(
            f"覆盖率下降：当前 {current:.1f}%，基线 {baseline['total']}%（下限 {floor:.1f}%）\n"
            f"补充测试，或在提交说明里写明原因后手动下调 {BASELINE.name} 的 total。",
            file=sys.stderr,
        )
        return 1

    if current > float(baseline.get("total", 0)) + 1.0:
        print(
            f"覆盖率已提升到 {current:.1f}%（基线 {baseline['total']}%）。"
            f"建议把 {BASELINE.name} 的 total 更新为 {current:.2f}，锁住这次提升。"
        )
        return 0

    print(f"覆盖率 {current:.1f}%（{covered}/{total}），基线 {baseline['total']}%，通过")
    return 0


if __name__ == "__main__":
    sys.exit(main())
