#!/usr/bin/env python3
"""tools/check_errkind.py 的回归测试（标准库 unittest）。

两道规则曾经失效，而且失效时门禁照样通过：
1. 「登记了但源码里不存在」的孤儿检测空转——扫描集合把分类表自己也算了进去，
   于是表里每个码都能在表里匹配到自己；
2. 「WriteErrC 发出了未登记的码」只认第一参数名叫 w，helper 里叫 resp/rw 就漏检。
下面的用例在临时目录里造一份迷你仓库，直接跑 main()，盯住这两条不会再退化。
"""
from __future__ import annotations

import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_errkind as c  # noqa: E402


class MiniRepo:
    """在临时目录里搭一个最小可扫描的仓库结构。"""

    def __init__(
        self,
        table_codes: dict[str, str],
        emitted: list[tuple[str, str]],
        extra_files: dict[str, str] | None = None,
    ) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        root = Path(self.tmp.name)
        core = root / "internal" / "core"
        api = root / "internal" / "httpapi"
        core.mkdir(parents=True)
        api.mkdir(parents=True)
        lines = ["package core", "", "var errKindTable = map[string]ErrKind{"]
        for code, kind in table_codes.items():
            lines.append(f'\t"{code}": {kind},')
        lines.append("}")
        (core / "errkind.go").write_text("\n".join(lines) + "\n", encoding="utf-8")

        # 发射点：第一参数名故意不用 w，模拟 helper 里的命名习惯。
        calls = "\n".join(
            f'func f{i}({arg} http.ResponseWriter) {{ WriteErrC({arg}, 500, "{code}", "x", nil) }}'
            for i, (arg, code) in enumerate(emitted)
        )
        (api / "server_x.go").write_text(
            "package httpapi\n\nimport \"net/http\"\n\n" + calls + "\n", encoding="utf-8")
        for rel, text in (extra_files or {}).items():
            p = root / rel
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_text(text, encoding="utf-8")
        self.root = root

    def patches(self):
        root = self.root
        return [
            mock.patch.object(c, "ROOT", root),
            mock.patch.object(c, "TABLE", root / "internal" / "core" / "errkind.go"),
            mock.patch.object(c, "HTTP_DIR", root / "internal" / "httpapi"),
            mock.patch.object(c, "GO_ROOT", root / "internal"),
        ]

    def run_main(self) -> int:
        patches = self.patches()
        for p in patches:
            p.start()
        try:
            return c.main()
        finally:
            for p in reversed(patches):
                p.stop()

    def close(self) -> None:
        self.tmp.cleanup()


class EmittedRegexTest(unittest.TestCase):
    def test_first_argument_can_have_any_name(self) -> None:
        for arg in ("w", "resp", "rw", "out", "w2"):
            src = f'func f({arg} http.ResponseWriter) {{ WriteErrC({arg}, 500, "some_code", "x", nil) }}'
            self.assertEqual(c.RE_EMIT.findall(src), ["some_code"], f"第一参数名为 {arg} 时应被识别")

    def test_status_expression_is_tolerated(self) -> None:
        src = 'WriteErrC(w, http.StatusConflict, "busy_code", "忙", nil)'
        self.assertEqual(c.RE_EMIT.findall(src), ["busy_code"])

    def test_no_false_positive_without_code_literal(self) -> None:
        src = 'WriteErrC(w, 500, someCode, "x", nil)'
        self.assertEqual(c.RE_EMIT.findall(src), [])

    def test_multiline_call_is_recognized(self) -> None:
        # gofmt 会把参数多的调用折成多行；换行不能让发射点变回「看不见」。
        src = 'WriteErrC(\n\tresp,\n\thttp.StatusConflict,\n\t"busy_code",\n\t"忙",\n\tnil,\n)'
        self.assertEqual(c.RE_EMIT.findall(src), ["busy_code"])


class DynamicCodeExtractionTest(unittest.TestCase):
    def test_struct_literal_top_level_code_only(self) -> None:
        src = '''
func f() *TagEditFail {
    return &TagEditFail{Status: 400, Code: "cover_empty",
        Params: TagEditFailParams{DetailCode: "nested_detail_code"}}
}
'''
        self.assertEqual(
            c.struct_literal_codes(src, ("TagEditFail", "IntakeError"), "Code"),
            {"cover_empty"},
        )

    def test_prepared_error_code(self) -> None:
        src = 'return Prepared{ErrorCode: "play_transcode_failed"}'
        self.assertEqual(
            c.struct_literal_codes(src, ("Prepared",), "ErrorCode"),
            {"play_transcode_failed"},
        )

    def test_dynamic_struct_missing_from_table_is_reported(self) -> None:
        repo = MiniRepo(
            {"auto_cycle_busy": "ErrKindTransient"},
            [("w", "auto_cycle_busy")],
            {
                "internal/app/x.go": 'package app\nfunc f() *TagEditFail {\n\treturn &TagEditFail{Code: "zz_dynamic_probe", Status: 400}\n}\n',
                "internal/playback/x.go": 'package playback\nfunc g() Prepared { return Prepared{ErrorCode: "zz_play_probe"} }\n',
            },
        )
        try:
            self.assertEqual(repo.run_main(), 1)
        finally:
            repo.close()

    def test_fix_flag_and_region_parse_sources_are_scanned(self) -> None:
        repo = MiniRepo(
            {"auto_cycle_busy": "ErrKindTransient"},
            [("w", "auto_cycle_busy")],
            {
                "internal/fix/flags.go": 'package fix\nfunc f() (bool, string) { return false, "zz_flag_probe" }\n',
                "internal/httpapi/server_regions.go": 'package httpapi\nfunc g() (string, string, string, string, string) { return "", "", "", "zz_region_probe", "x" }\n',
            },
        )
        try:
            self.assertEqual(repo.run_main(), 1)
        finally:
            repo.close()


class GateBehaviourTest(unittest.TestCase):
    def test_passes_when_table_and_emitters_agree(self) -> None:
        repo = MiniRepo({"auto_cycle_busy": "ErrKindTransient"}, [("resp", "auto_cycle_busy")])
        try:
            self.assertEqual(repo.run_main(), 0)
        finally:
            repo.close()

    def test_orphan_entry_is_reported(self) -> None:
        # 只在表里出现、没有任何发射点的码：必须失败（修复前这里会通过）。
        repo = MiniRepo(
            {"auto_cycle_busy": "ErrKindTransient", "zz_orphan_probe": "ErrKindFatal"},
            [("w", "auto_cycle_busy")],
        )
        try:
            self.assertEqual(repo.run_main(), 1)
        finally:
            repo.close()

    def test_emitted_code_missing_from_table_is_reported(self) -> None:
        # 发射点用非 w 的形参名：必须失败（修复前这里会通过）。
        repo = MiniRepo({"auto_cycle_busy": "ErrKindTransient"}, [("resp", "zz_probe_code")])
        try:
            self.assertEqual(repo.run_main(), 1)
        finally:
            repo.close()

    def test_note_code_cannot_be_registered(self) -> None:
        repo = MiniRepo({"intake_note_auto": "ErrKindManual"}, [("w", "intake_note_auto")])
        try:
            self.assertEqual(repo.run_main(), 1)
        finally:
            repo.close()


class RealRepoTest(unittest.TestCase):
    def test_table_is_readable_and_non_empty(self) -> None:
        self.assertGreater(len(c.registered()), 100)

    def test_current_repo_passes(self) -> None:
        # 正常状态下门禁必须通过：同时防止规则被改成「永远报错」。
        self.assertEqual(c.main(), 0)


if __name__ == "__main__":
    unittest.main()
