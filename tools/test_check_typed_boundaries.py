#!/usr/bin/env python3
"""tools/check_typed_boundaries.py 的回归测试（标准库 unittest）。

门禁最容易在重构中静默失效：分类字段漏校验、domain 存量消失没人发现、
新增公开面绕过扫描。这里用临时迷你仓库直接跑 main() 钉住这些行为。
"""
from __future__ import annotations

import contextlib
import io
import json
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_typed_boundaries as c  # noqa: E402


def meta(kind: str, reason: str = "测试边界理由") -> dict[str, str]:
    return {
        "kind": kind,
        "owner": "tester",
        "reason": reason,
        "review_after": "2027-12-31",
    }


class MiniRepo:
    def __init__(self, files: dict[str, str], symbols: dict[str, dict[str, str]]) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        for rel, text in files.items():
            path = self.root / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text, encoding="utf-8")
        self.allowlist = self.root / "tools" / "typed_boundaries_allowlist.json"
        self.allowlist.parent.mkdir(parents=True, exist_ok=True)
        self.write_allowlist(symbols)

    def write_allowlist(self, symbols: dict) -> None:
        self.allowlist.write_text(
            json.dumps({"note": "test", "symbols": symbols}, ensure_ascii=False),
            encoding="utf-8",
        )

    def run_main(self, *args: str) -> tuple[int, str]:
        patches = [
            mock.patch.object(c, "ROOT", self.root),
            mock.patch.object(c, "INTERNAL", self.root / "internal"),
            mock.patch.object(c, "ALLOWLIST", self.allowlist),
            mock.patch.object(sys, "argv", ["check_typed_boundaries.py", *args]),
        ]
        for p in patches:
            p.start()
        out = io.StringIO()
        try:
            with contextlib.redirect_stdout(out):
                code = c.main()
        finally:
            for p in reversed(patches):
                p.stop()
        return code, out.getvalue()

    def close(self) -> None:
        self.tmp.cleanup()


DEMO = "package demo\n\ntype Raw = map[string]any\n\nfunc Foo(v map[string]any) {}\n"


class TypedBoundaryGateTest(unittest.TestCase):
    def test_reports_domain_and_boundary_counts(self) -> None:
        repo = MiniRepo(
            {"internal/demo/demo.go": DEMO},
            {
                "internal/demo/demo.go:Raw": meta("domain"),
                "internal/demo/demo.go:Foo": meta("json"),
            },
        )
        try:
            code, out = repo.run_main("--strict")
            self.assertEqual(code, 0, out)
            self.assertIn("domain 1 项", out)
            self.assertIn("boundary 1 项", out)
            self.assertIn("json 1", out)
        finally:
            repo.close()

    def test_unregistered_dynamic_map_symbol_fails(self) -> None:
        repo = MiniRepo({"internal/demo/demo.go": DEMO}, {})
        try:
            code, out = repo.run_main("--strict")
            self.assertEqual(code, 1)
            self.assertIn("internal/demo/demo.go:Raw", out)
        finally:
            repo.close()

    def test_domain_item_disappearing_fails_strict_ratchet(self) -> None:
        repo = MiniRepo(
            {"internal/demo/demo.go": "package demo\n\nfunc Foo(v map[string]any) {}\n"},
            {
                "internal/demo/demo.go:Foo": meta("json"),
                "internal/demo/old.go:Retired": meta("domain"),
            },
        )
        try:
            code, out = repo.run_main("--strict")
            self.assertEqual(code, 1)
            self.assertIn("已经不再使用", out)
            self.assertIn("internal/demo/old.go:Retired", out)
        finally:
            repo.close()

    def test_missing_reason_or_kind_is_rejected(self) -> None:
        repo = MiniRepo({"internal/demo/demo.go": DEMO}, {})
        try:
            missing_reason = {"kind": "json", "owner": "tester", "review_after": "2027-12-31"}
            repo.write_allowlist({"internal/demo/demo.go:Raw": missing_reason})
            code, out = repo.run_main("--strict")
            self.assertEqual(code, 1)
            self.assertIn("缺少必填字段 reason", out)

            invalid_kind = meta("legacy")
            repo.write_allowlist({"internal/demo/demo.go:Raw": invalid_kind})
            code, out = repo.run_main("--strict")
            self.assertEqual(code, 1)
            self.assertIn("kind", out)
        finally:
            repo.close()

    def test_non_domain_pending_reason_is_rejected(self) -> None:
        repo = MiniRepo(
            {"internal/demo/demo.go": "package demo\n\nfunc Foo(v map[string]any) {}\n"},
            {
                "internal/demo/demo.go:Foo": meta("json", "历史接口边界，待后续类型化"),
            },
        )
        try:
            code, out = repo.run_main("--strict")
            self.assertEqual(code, 1)
            self.assertIn("应归类为 domain", out)
        finally:
            repo.close()

    def test_non_domain_vague_typing_phrase_is_rejected(self) -> None:
        repo = MiniRepo(
            {"internal/demo/demo.go": "package demo\n\nfunc Foo(v map[string]any) {}\n"},
            {
                "internal/demo/demo.go:Foo": meta("json", "历史 raw map helper：按调用频率评估是否类型化，可长期保留"),
            },
        )
        try:
            code, out = repo.run_main("--strict")
            self.assertEqual(code, 1)
            self.assertIn("应归类为 domain", out)
        finally:
            repo.close()

    def test_same_package_file_move_keeps_baseline_match(self) -> None:
        repo = MiniRepo(
            {"internal/demo/new_file.go": DEMO},
            {
                "internal/demo/old_file.go:Raw": meta("domain"),
                "internal/demo/old_file.go:Foo": meta("json"),
            },
        )
        try:
            code, out = repo.run_main("--strict")
            self.assertEqual(code, 0, out)
        finally:
            repo.close()


if __name__ == "__main__":
    unittest.main()