#!/usr/bin/env python3
"""前端 i18n 门禁入口（CI/本地通用）。

真正的检查逻辑在 webapp/scripts/check-i18n.mjs（TypeScript AST 版）：
词典一致性、t() 静态 key、兼容边界中文兜底、审计动作码/错误码双向对齐、
WriteErrC 静态 params 占位符对齐与 UI 死词条。
保留本脚本是为了让 CI 与历史命令 `python tools/check_i18n.py` 继续可用。
"""

import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "webapp" / "scripts" / "check-i18n.mjs"


def main() -> int:
    if not SCRIPT.exists():
        print("找不到 i18n 门禁脚本：%s" % SCRIPT)
        return 1
    node = shutil.which("node")
    if not node:
        print("找不到 node，无法运行前端 i18n 门禁（需要 Node.js 22+）")
        return 1
    return subprocess.run([node, str(SCRIPT), *sys.argv[1:]], cwd=str(ROOT)).returncode


if __name__ == "__main__":
    sys.exit(main())