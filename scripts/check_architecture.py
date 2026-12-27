#!/usr/bin/env python3
"""架构约束机器检查（P1-1）。

五条规则：
  1. internal/platform/** 与 pkg/** 不得 import internal/modules/**（内核不反向依赖业务）
  2. 数据库方言/驱动字面量判断只允许出现在白名单文件（防止业务模块散落方言分支）
  3. pkg/** 公开导出签名快照：变更必须显式 --update（防止偷改公共 API）
  4. 业务模块之间不得实体导入（跨模块走 modulekit 服务供给，白名单见 MODULE_EDGE_EXEMPT）
  5. 模块不得直查不属于自己（且不在依赖闭包内）的业务模型（可选表裁剪后缺表保护）

用法：
  python3 scripts/check_architecture.py            # 检查，违规非零退出
  python3 scripts/check_architecture.py --update   # 重新生成 pkg 签名快照

设计说明：规则 2 不做「内核不得出现业务词」的静态黑名单（在 Go 里 category/order
等是中性词，会误伤），改为更贴合 Go 项目的 import 边界 + 方言判断白名单。
"""
from __future__ import annotations

import hashlib
import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SNAPSHOT = ROOT / "pkg" / ".api-snapshot.json"

# 允许出现方言/驱动字面量判断的文件（相对仓库根）。
# 这些位置要么本身就是驱动选择层，要么必须按驱动分支：
#   - config：ResolveDriver / 校验 / 默认值
#   - database：GORM dialector 选择
#   - migrate：goose dialect 映射
#   - platform/backup：备份必须按驱动分支（转储/恢复工具不同）
#   - bootstrap/runtime：启动期按驱动做 SQLite 特判
#
# 条目以 "/" 结尾表示「整个包都允许」：方言判断属于包级职责，按文件列会在
# 按用例拆文件后误报（同一个包里换了个文件名不该算违规）。
DIALECT_WHITELIST = {
    "internal/platform/config/",
    "internal/platform/database/",
    "internal/platform/migrate/",
    "internal/platform/backup/",
    "internal/bootstrap/runtime.go",
}


def _dialect_allowed(path: str) -> bool:
    for entry in DIALECT_WHITELIST:
        if entry.endswith("/"):
            if path.startswith(entry):
                return True
        elif path == entry:
            return True
    return False

DIALECT_LITERAL = re.compile(r'"(sqlite|mysql|postgres|postgresql|mariadb)"')
# 只把「出现在比较/分支上下文」的方言字面量算作违规，避免 import 路径、
# 日志文案、配置键里的同名字面量误报。
DIALECT_BRANCH = re.compile(
    r'(==|!=)\s*"'          # x == "sqlite"
    r'|case\s+[^:\n]*"'      # case "sqlite": / case x, "mysql":
    r'|switch\s+[^:\n]*"'    # switch x { 里当场比较（少见的简写）
    r'|strings\.Contains\([^)]*"'  # strings.Contains(driver, "mysql")
)

IMPORT_MODULES = re.compile(r'"github\.com/MITEZ360/tenon/internal/modules(?:/[^"]*)?"')

# ---------------------------------------------------------------- 规则 4 数据
MODULES_PKG_PREFIX = "github.com/MITEZ360/tenon/internal/modules/"

# 业务模块之间不得实体导入：模块只能依赖 internal/platform 与 pkg，跨模块
# 一律走 modulekit 的服务供给（Provide / Lookup）。
#
# 下表是开机时的历史欠账，每条必须写清「为什么现在还没消」和「怎么消」。
# 它是一条白名单，不是豁免开关：只能删条目，不能新增。删掉一条就永久少一处
# 漂移点；新增一条意味着模块边界又漏了。真正要新增，先想清楚代价再改这里。
MODULE_EDGE_EXEMPT: dict[tuple[str, str], str] = {
    # 当前为空：全部跨模块调用已改走 modulekit 契约（contracts.go 的令牌 + 接口）。
    # 这里必须保持为空。真需要临时放行时，条目要写清原因与消除路径，并当次
    # 提交里就有对应的消除计划；白名单只减不增。
}


def go_list_imports(patterns: list[str]) -> dict[str, list[str]]:
    """返回 package → 直接 import 列表。只读直接边，避免把传递依赖误报成直接依赖。"""
    import subprocess

    proc = subprocess.run(
        ["go", "list", "-f", '{{.ImportPath}}|{{join .Imports " "}}', *patterns],
        cwd=ROOT,
        capture_output=True,
        text=True,
    )
    if proc.returncode != 0:
        raise RuntimeError(proc.stderr.strip() or "go list 失败")
    out: dict[str, list[str]] = {}
    for line in proc.stdout.splitlines():
        pkg, _, imports = line.partition("|")
        out[pkg.strip()] = imports.split()
    return out


def module_of(pkg: str) -> str:
    """包路径 → 所属业务模块名；不是业务模块返回空串。"""
    if not pkg.startswith(MODULES_PKG_PREFIX):
        return ""
    return pkg[len(MODULES_PKG_PREFIX):].split("/")[0]


def rule_module_isolation() -> list[str]:
    violations: list[str] = []
    try:
        graph = go_list_imports(["./internal/modules/..."])
    except RuntimeError as e:
        return [f"[module-isolation] 无法读取模块依赖图: {e}"]

    for pkg, imports in sorted(graph.items()):
        owner = module_of(pkg)
        if not owner:
            continue
        for target in imports:
            other = module_of(target)
            if not other or other == owner:
                continue
            if (owner, other) in MODULE_EDGE_EXEMPT:
                continue
            violations.append(
                f"[module-isolation] {owner} → {other}：业务模块之间不得实体导入。"
                f"跨模块能力走 modulekit 的服务供给，共享值类型放 internal/model 或 internal/platform"
            )
    return violations


def go_files(base: Path) -> list[Path]:
    return sorted(p for p in base.rglob("*.go") if not p.name.endswith("_test.go"))


def rel(p: Path) -> str:
    return p.relative_to(ROOT).as_posix()


def rule_import_boundary() -> list[str]:
    violations: list[str] = []
    scopes = [ROOT / "internal" / "platform", ROOT / "pkg"]
    for base in scopes:
        for p in go_files(base):
            for no, line in enumerate(p.read_text(encoding="utf-8").splitlines(), 1):
                if IMPORT_MODULES.search(line):
                    violations.append(f"[import-boundary] {rel(p)}:{no} 内核/公共包不得 import 业务模块: {line.strip()}")
    return violations


def rule_dialect_whitelist() -> list[str]:
    violations: list[str] = []
    for base in [ROOT / "internal", ROOT / "pkg", ROOT / "cmd"]:
        for p in go_files(base):
            r = rel(p)
            if _dialect_allowed(r):
                continue
            for no, line in enumerate(p.read_text(encoding="utf-8").splitlines(), 1):
                s = line.strip()
                if s.startswith("//"):
                    continue
                if DIALECT_LITERAL.search(line) and DIALECT_BRANCH.search(line):
                    violations.append(f"[dialect-whitelist] {r}:{no} 方言判断只允许出现在白名单文件: {s}")
    return violations


# pkg 导出签名提取：捕获顶层 func / type / const / var 声明（含方法接收者）。
EXPORT_RE = re.compile(
    r"^(func\s+(?:\([^)]*\)\s*)?[A-Z]\w*"
    r"|type\s+[A-Z]\w*"
    r"|const\s+[A-Z]\w*"
    r"|var\s+[A-Z]\w*)",
    re.MULTILINE,
)


def build_snapshot() -> dict:
    result: dict[str, list[str]] = {}
    for p in go_files(ROOT / "pkg"):
        decls: list[str] = []
        for line in p.read_text(encoding="utf-8").splitlines():
            s = line.strip()
            if s.startswith("//"):
                continue
            m = EXPORT_RE.match(s)
            if m:
                # 归一化空白与行尾，忽略具体函数体
                decls.append(re.sub(r"\s+", " ", s).rstrip(" {"))
        if decls:
            result[rel(p)] = sorted(decls)
    return result


def rule_pkg_snapshot(update: bool) -> list[str]:
    current = build_snapshot()
    if update:
        SNAPSHOT.write_text(json.dumps(current, ensure_ascii=False, indent=2, sort_keys=True) + "\n", encoding="utf-8")
        print(f"已更新 pkg 导出签名快照: {rel(SNAPSHOT)}（{sum(len(v) for v in current.values())} 项）")
        return []
    if not SNAPSHOT.exists():
        return [f"[pkg-snapshot] 缺少快照 {rel(SNAPSHOT)}，请运行: python3 scripts/check_architecture.py --update"]
    old = json.loads(SNAPSHOT.read_text(encoding="utf-8"))
    violations: list[str] = []
    for path in sorted(set(old) | set(current)):
        before, after = old.get(path, []), current.get(path, [])
        if before == after:
            continue
        removed = [d for d in before if d not in after]
        added = [d for d in after if d not in before]
        detail = []
        if removed:
            detail.append("移除: " + "; ".join(removed[:3]))
        if added:
            detail.append("新增: " + "; ".join(added[:3]))
        violations.append(f"[pkg-snapshot] {path} 导出签名变更（{ ' | '.join(detail) }）；确认后运行 --update")
    return violations



MODEL_REF = re.compile(r'\bmodel\.([A-Z][A-Za-z0-9_]*)')


def rule_model_ownership() -> list[str]:
    """规则 5：业务模块不得直查未声明依赖的其他模块专属模型。

    底座模型（User/Role/Menu/Dept/Session/LoginLog/Notice 等未在任何 Spec.Models
    声明的表）允许读取；专属模型只能由声明它的模块或依赖闭包内的消费者访问。
    """
    import subprocess

    try:
        proc = subprocess.run(
            ["go", "run", "./cmd/modlist", "-json", "-"],
            cwd=ROOT, capture_output=True, text=True, timeout=120,
        )
    except Exception as e:  # noqa: BLE001
        return [f"[model-ownership] 无法读取模块模型清单: {e}"]
    if proc.returncode != 0:
        return [f"[model-ownership] modlist 导出失败: {proc.stderr.strip()}"]
    try:
        doc = json.loads(proc.stdout)
    except Exception as e:  # noqa: BLE001
        return [f"[model-ownership] 解析模块模型清单失败: {e}"]
    # 一个包可以注册多个模块（system 包注册 environment 等），一个模型也可能
    # 同时出现在多个模块的 Models 中（govconfig/route 共用 GovRelease）。
    owners: dict[str, set[str]] = {}
    deps: dict[str, list[str]] = {}
    pkg_modules: dict[str, set[str]] = {}
    for m in doc.get("modules", []):
        deps[m["name"]] = list(m.get("dependsOn") or [])
        suite = m.get("pkg", "").rsplit("/modules/", 1)[-1]
        pkg_modules.setdefault(suite, set()).add(m["name"])
        for model_name in m.get("models") or []:
            owners.setdefault(model_name, set()).add(m["name"])

    def closure(name: str) -> set[str]:
        seen: set[str] = set()
        stack = [name]
        while stack:
            cur = stack.pop()
            for d in deps.get(cur, []):
                if d not in seen:
                    seen.add(d)
                    stack.append(d)
        return seen

    violations: list[str] = []
    mod_root = ROOT / "internal" / "modules"
    for path in sorted(mod_root.rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        rel = path.relative_to(ROOT).as_posix()
        parts = path.relative_to(mod_root).parts
        if len(parts) < 2:
            continue
        suite = parts[0]
        allowed: set[str] = set()
        for mod in pkg_modules.get(suite, {suite}):
            allowed |= closure(mod) | {mod}
        for lineno, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
            for m in MODEL_REF.finditer(line):
                model_name = m.group(1)
                own = owners.get(model_name)
                if own and not (own & allowed):
                    violations.append(
                        f"[model-ownership] {rel}:{lineno} 包 {suite} 直查模型 "
                        f"model.{model_name}（归属 {sorted(own)}，且不在依赖闭包内）"
                    )
    return violations


def main() -> int:
    update = "--update" in sys.argv[1:]
    violations: list[str] = []
    violations += rule_import_boundary()
    violations += rule_dialect_whitelist()
    violations += rule_module_isolation()
    violations += rule_pkg_snapshot(update)
    violations += rule_model_ownership()
    if violations:
        print(f"架构约束检查失败（{len(violations)} 项）：", file=sys.stderr)
        for v in violations:
            print("  " + v, file=sys.stderr)
        return 1
    print("架构约束检查通过（import 边界 / 方言白名单 / 模块隔离 / pkg 签名快照 / 模型归属）")
    return 0


if __name__ == "__main__":
    sys.exit(main())
