#!/usr/bin/env python3
"""tools/check_dead_exports.py 的噪声剥离回归测试（标准库 unittest）。"""
from __future__ import annotations

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_dead_exports as c  # noqa: E402


class StripNoiseTest(unittest.TestCase):
    def test_jsx_multiple_closing_tags_do_not_swallow_code(self) -> None:
        src = "<div>{foo}</div><span>{bar}</span>\nconst y = baz;"
        out = c.strip_noise(src)
        self.assertIn("foo", out)
        self.assertIn("bar", out)
        self.assertIn("baz", out)
        self.assertNotIn("< span>", out)

    def test_jsx_text_apostrophes_do_not_swallow_expressions(self) -> None:
        src = "<p>Don't use Foo</p><div>{Bar}</div><p>user's</p>\nconst z = qux;"
        out = c.strip_noise(src)
        self.assertIn("Bar", out)
        self.assertIn("qux", out)
        self.assertNotIn("Don't", out)

    def test_nested_tags_and_components_keep_tag_names_and_code(self) -> None:
        src = (
            "return (<><Foo bar=\"x\" title='y'>{__t(\"go\")}</Foo>"
            "<Bar />{cond ? <Baz /> : null}</>);"
        )
        out = c.strip_noise(src)
        for name in ("Foo", "Bar", "Baz", "cond", "__t", "return"):
            self.assertIn(name, out)
        self.assertNotIn("title", out)
        self.assertNotIn('"go"', out)

    def test_jsx_text_quotes_and_gt_are_text(self) -> None:
        src = 'return <p>a > b, say "hello {Value}"</p>;'
        out = c.strip_noise(src)
        self.assertIn("Value", out)
        self.assertNotIn("hello", out)
        self.assertNotIn('"hello', out)

    def test_regex_division_and_comments(self) -> None:
        src = (
            "const a = x / y / z;\n"
            "const r = /['/*]/g;\n"
            "// don't swallow Hidden\n"
            "const s = 'Noise Name';\n"
            "const t = `ok ${Kept}`;\n"
        )
        out = c.strip_noise(src)
        for name in ("x", "y", "z", "r", "s", "t", "Kept"):
            self.assertIn(name, out)
        for gone in ("Hidden", "Noise", "Name"):
            self.assertNotIn(gone, out)

    def test_ts_generic_arrow_not_treated_as_jsx(self) -> None:
        src = "const f = <T,>(x: T) => x; const y = after;"
        out = c.strip_noise(src)
        for name in ("f", "x", "y", "after"):
            self.assertIn(name, out)

    def test_ts_mode_keeps_type_assertion_style_operators(self) -> None:
        src = "const v = <Foo>bar; const w = baz;"
        out = c.strip_noise(src, tsx=False)
        for name in ("v", "Foo", "bar", "w", "baz"):
            self.assertIn(name, out)

    def test_tsx_generic_function_type_not_treated_as_jsx(self) -> None:
        src = "const f: <T>(x: T) => T = someFn;\nconst later = usedOther;"
        out = c.strip_noise(src)
        for name in ("const f", "T", "x", "someFn", "later", "usedOther"):
            self.assertIn(name, out)

    def test_jsx_followed_by_division_keeps_identifiers(self) -> None:
        src = "const el = <div/> / width / height;\nconst later = usedOther;"
        out = c.strip_noise(src)
        for name in ("const el", "width", "height", "later", "usedOther"):
            self.assertIn(name, out)

    def test_tsx_generic_function_type_default_param(self) -> None:
        src = "type F = <T = string>(x: T) => T;\nconst y = later;"
        out = c.strip_noise(src)
        for name in ("type F", "T", "string", "x", "const y", "later"):
            self.assertIn(name, out)

    def test_tsx_generic_function_type_const_modifier(self) -> None:
        src = "type F = <const T>(x: T) => T;\nconst y = later;"
        out = c.strip_noise(src)
        for name in ("type F", "const T", "x", "const y", "later"):
            self.assertIn(name, out)

    def test_tsx_generic_jsx_tag_keeps_expression(self) -> None:
        src = "return <Select<string>>it's {usedSymbol} user's</Select>;"
        out = c.strip_noise(src)
        for name in ("Select", "usedSymbol"):
            self.assertIn(name, out)
        for gone in ("it's", "user's", "<Select<string>>", "</Select>"):
            self.assertNotIn(gone, out)

    def test_comment_separated_adjacent_jsx_keeps_expression(self) -> None:
        cases = [
            "<div>{a}</div> /* c */ <span>it's {usedSymbol} user's</span>\n"
            "const later = usedOther;",
            "<div>{a}</div> // c\n<span>it's {usedSymbol} user's</span>\n"
            "const later = usedOther;",
        ]
        for src in cases:
            out = c.strip_noise(src)
            for name in ("a", "usedSymbol", "later", "usedOther"):
                self.assertIn(name, out)
            for gone in ("it's", "user's", "<span"):
                self.assertNotIn(gone, out)

    def test_adjacent_jsx_elements_with_apostrophes_keep_expression(self) -> None:
        src = (
            "<div>{a}</div><span>it's {usedSymbol} user's</span>\n"
            "const later = usedOther;"
        )
        out = c.strip_noise(src)
        for name in ("a", "usedSymbol", "later", "usedOther"):
            self.assertIn(name, out)
        for gone in ("it's", "user's", "<span", "< div", "span>"):
            self.assertNotIn(gone, out)


if __name__ == "__main__":
    unittest.main()
