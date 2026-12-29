#!/usr/bin/env python3
"""tools/check_primitive_calls.py 的回归测试（标准库 unittest）。

验证硬规则不可绕过、Walk/RenameRetry 逐文件例外生效、例外元数据必填，
以及注释和测试文件不会误触发门禁。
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
import check_primitive_calls as c  # noqa: E402


def exc(rule: str, path: str, **overrides: str) -> dict[str, str]:
    item = {
        "rule": rule,
        "path": path,
        "owner": "tester",
        "reason": "测试例外理由",
        "review_after": "2027-12-31",
    }
    item.update(overrides)
    return item


class MiniRepo:
    def __init__(self, files: dict[str, str], exceptions: list[dict[str, str]] | None = None) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        for rel, text in files.items():
            path = self.root / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text, encoding="utf-8")
        self.exceptions = self.root / "tools" / "primitive_calls_allowlist.json"
        self.exceptions.parent.mkdir(parents=True, exist_ok=True)
        self.exceptions.write_text(
            json.dumps({"note": "test", "exceptions": exceptions or []}, ensure_ascii=False),
            encoding="utf-8",
        )

    def run_main(self) -> tuple[int, str]:
        patches = [
            mock.patch.object(c, "ROOT", self.root),
            mock.patch.object(c, "EXCEPTIONS", self.exceptions),
            mock.patch.object(sys, "argv", ["check_primitive_calls.py"]),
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


class PrimitiveCallGateTest(unittest.TestCase):
    def test_hard_rules_still_block(self) -> None:
        repo = MiniRepo(
            {
                "internal/demo/bad.go": (
                    "package demo\n"
                    'import "github.com/fsnotify/fsnotify"\n'
                    'func bad() { _ = os.Rename("a", "b"); _ = filepath.EvalSymlinks("x"); _ = fsnotify.NewWatcher() }\n'
                ),
            }
        )
        try:
            code, out = repo.run_main()
            self.assertEqual(code, 1)
            self.assertIn("禁止直接调用 os.Rename", out)
            self.assertIn("禁止直接调用 fsnotify", out)
            self.assertIn("禁止直接调用 filepath.EvalSymlinks", out)
        finally:
            repo.close()

    def test_walk_and_rename_retry_require_base_dir_or_exception(self) -> None:
        repo = MiniRepo(
            {
                "internal/filetx/overwrite.go": (
                    "package filetx\nfunc f(s, d string) error { return atomicfs.RenameRetry(s, d) }\n"
                ),
                "internal/fswalk/walk.go": (
                    "package fswalk\nfunc f(p string) { _ = filepath.WalkDir(p, nil) }\n"
                ),
                "internal/demo/allowed.go": (
                    "package demo\n"
                    'func f(p string) { _ = filepath.Walk(p, nil); _ = atomicfs.RenameRetry("a", "b") }\n'
                ),
            },
            [
                exc("filepath.Walk/WalkDir", "internal/demo/allowed.go"),
                exc("atomicfs.RenameRetry", "internal/demo/allowed.go"),
            ],
        )
        try:
            code, out = repo.run_main()
            self.assertEqual(code, 0, out)

            bad_walk = repo.root / "internal/demo/new_walk.go"
            bad_walk.write_text(
                "package demo\nfunc f(p string) { _ = filepath.WalkDir(p, nil) }\n",
                encoding="utf-8",
            )
            code, out = repo.run_main()
            self.assertEqual(code, 1)
            self.assertIn("internal/demo/new_walk.go", out)
            self.assertIn("filepath.Walk/WalkDir", out)
            bad_walk.unlink()

            bad_rename = repo.root / "internal/demo/new_rename.go"
            bad_rename.write_text(
                'package demo\nfunc f() { _ = atomicfs.RenameRetry("a", "b") }\n',
                encoding="utf-8",
            )
            code, out = repo.run_main()
            self.assertEqual(code, 1)
            self.assertIn("internal/demo/new_rename.go", out)
            self.assertIn("atomicfs.RenameRetry", out)
        finally:
            repo.close()

    def test_exception_metadata_is_required(self) -> None:
        files = {
            "internal/demo/allowed.go": (
                "package demo\nfunc f(p string) { _ = filepath.WalkDir(p, nil) }\n"
            )
        }
        item = exc("filepath.Walk/WalkDir", "internal/demo/allowed.go")
        del item["reason"]
        repo = MiniRepo(files, [item])
        try:
            code, out = repo.run_main()
            self.assertEqual(code, 1)
            self.assertIn("缺少必填字段 reason", out)
        finally:
            repo.close()

        repo = MiniRepo(files, [exc("os.Rename", "internal/demo/allowed.go")])
        try:
            code, out = repo.run_main()
            self.assertEqual(code, 1)
            self.assertIn("不支持开放例外", out)
        finally:
            repo.close()

    def test_comments_and_tests_are_ignored(self) -> None:
        repo = MiniRepo(
            {
                "internal/demo/comment.go": (
                    "package demo\n"
                    "// filepath.WalkDir(p, nil); atomicfs.RenameRetry(a, b); os.Rename(a, b)\n"
                    "var _ = 1\n"
                ),
                "internal/demo/demo_test.go": (
                    'package demo\nfunc f(p string) { _ = filepath.Walk(p, nil); _ = atomicfs.RenameRetry("a", "b") }\n'
                ),
            }
        )
        try:
            code, out = repo.run_main()
            self.assertEqual(code, 0, out)
        finally:
            repo.close()


if __name__ == "__main__":
    unittest.main()