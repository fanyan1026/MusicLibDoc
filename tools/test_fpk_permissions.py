#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""tools/fpk_permissions.py 的回归测试（标准库 unittest，不依赖 fnpack）。"""
import base64
import gzip
import hashlib
import io
import json
import os
import shutil
import ssl
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import build_fpk as bf  # noqa: E402
import fpk_permissions as fp  # noqa: E402

# 仅用于单元测试的固定 RSA 密钥/证书，不对应任何真实开发者账号。
TEST_KEY_PEM = b"""-----BEGIN PRIVATE KEY-----
MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQCjMKI4UZ597fQg
0hspsRjRyOTWmezjiYWZSjhlF9+gHf77NquH4ilk4ALw3Wz9JRcIL1wqCTYyZcJy
4wiM2Bl1mHTW1V5M4CMl9PDwSefovIpqRqjTlc1OrccX1r0l7S0zJlsxPCGcp14P
Hzm2JLmkU0eILlVgjWkjkOyJLTuRVjLons1jXidSfiz7v12gXpLRJcV2mSgSbz2S
ebE5eF/noWiZctAtZy2aNLUmsiVhHw63pvdz2v/KCXyntd68yRErg5vpILXCqf0B
UaCy9k8KX2B+SG6NuUpwkRLO//pDPmaU4sx7DvfcsTRSqUoo1rq6T6JpjgwMKimK
Fpiiyq3LAgMBAAECggEAFzeYHMMf9XKhRPofezMDAPW/+Pg1R7oNE94HX/qhijo6
SKtihBadJQjp4jLeirV4LWXvitt8pnbrz0SVttQX6y8hkF8S54UL+x56GPWq1OXe
G3iqFFA/wW3f4XhfuMGhqKFQYBTaA1ucejJLF6rp7oMarjlJVE9KIhFAVdPloauT
brmcOPM6U8HEKLWBKStADmPeJ/2Jr2LslrGPaPRP4JaxW/TtbYIPFxWmZHWEzpxZ
1u96sOBmqYli7Z6Tc+DeRAK9ifpXcxqXT9xoYf+DNn9y39FYVa009e7+yF9vrGpT
HjBiIqir8DXhy4Hz+cqktGDr4IZreKAbnCVKETy7gQKBgQDgvkEQ6MzgS2ZEPI4g
tpbCm1gaz8z1U9V7V2ioMb8F0Ll/QQjRVvaavqWuo5L0lKnDm5aukfHQBQVFL94Z
4RbIyhKqt6NgymFqYffYUoQmROKlAsWFicMIe75Rje5O2Zm0Y4bg6pwr/ayLom+T
TyO4V6uTD9NaYswA6HhHTouqkQKBgQC54tePYW7QAZmBAULCKpDB/3FKHrvl870f
bU6WvnqemFFmJIOoAn5JBkKMHDgV/36dt4nQuaFf0cE2EVXtbPwir9P2AX/tsgzD
GO8G6RHri1E0TyLrdV4wTFqyjhrIoUTxN74YEb6A8mg231jPBMnIwSefSkp0L7G6
eIT/VLfomwKBgAav4oO8SYxK8goJuzjh9e5obOCvWivaiLmYyjZm9IYZxcsxhi+k
ZMYJ8igWGeNJIRv+3ybmlMlZvORoHjWq6uCikpedyzCwFOHzdEpteh0hY5UBVhs5
FCKGfA01KegStW4WoAbFNExiyeWFucgqTKfJhANmLyW7VtKYGCwW/DThAoGBALVM
AG/QWJK5LK08vI7BkyQS7rya0ypJGki/hGnT56Ys6x8TN/EyVVcFqvwaPb1+zlAn
BVw04Kai3q3MJKGHrTZrhPCnr8z13iqec+qqgRbZb170XBuIAlBa+A60OH07hRE7
C8VP8Ry00F3MYkKu6dtKQEnE3G8LYW18REL/rstHAoGARUEPGuCwwYzhUvVCidGA
wKPpntvLbqYejg0RG2jPS8S6ZtSdde0Y1iF8+WFFjkk/qkOBBsj1BoH0aGXNfm0L
roOQZbgnbj/HYUnw6Jj5+x2dWSiQFIkcDPpN2e5iX0GmXImUg3qeGTe2TXXgEi+u
PUde7do8Aw2FWIE/Jw+0ikY=
-----END PRIVATE KEY-----
"""
TEST_CERT_PEM = b"""-----BEGIN CERTIFICATE-----
MIICwTCCAamgAwIBAgIBATANBgkqhkiG9w0BAQsFADAkMSIwIAYDVQQDDBlNdXNp
Y0xpYkRvYyBGUEsgdW5pdCB0ZXN0MB4XDTI2MDEwMTAwMDAwMFoXDTMwMDEwMTAw
MDAwMFowJDEiMCAGA1UEAwwZTXVzaWNMaWJEb2MgRlBLIHVuaXQgdGVzdDCCASIw
DQYJKoZIhvcNAQEBBQADggEPADCCAQoCggEBAKMwojhRnn3t9CDSGymxGNHI5NaZ
7OOJhZlKOGUX36Ad/vs2q4fiKWTgAvDdbP0lFwgvXCoJNjJlwnLjCIzYGXWYdNbV
XkzgIyX08PBJ5+i8impGqNOVzU6txxfWvSXtLTMmWzE8IZynXg8fObYkuaRTR4gu
VWCNaSOQ7IktO5FWMuiezWNeJ1J+LPu/XaBektElxXaZKBJvPZJ5sTl4X+ehaJly
0C1nLZo0tSayJWEfDrem93Pa/8oJfKe13rzJESuDm+kgtcKp/QFRoLL2TwpfYH5I
bo25SnCREs7/+kM+ZpTizHsO99yxNFKpSijWurpPommODAwqKYoWmKLKrcsCAwEA
ATANBgkqhkiG9w0BAQsFAAOCAQEAYLyorbxEdsODBE17b9oUYa2oK+sBn3n7XCVd
5ub3Ht1At84EMd/Y+7MFRXOemxre0F0UIsFzboTGv0aEyJOedihn6RJF5XvEo0YH
ulGPsFvfRyxVEP//hKCoOhbJ0I4rWvELQ+fJY1uvSnUxVQclHso33mu939Qt72+N
fYzCW3VzseZNS3644ViK6Ahs+TH8vEOVub3TKX1g+bNduul2w0B5rZI1qF56cn31
IZIJxmMtljzzK+nhIm19UTkNdepauMNikPuslxjOO0jGs66XCIuc0tAr+U1Qhivf
Rl/DWo35I1FbpGjo8UrzLcyrL893gb0hAqz0/sVwJ76RPDc9Qg==
-----END CERTIFICATE-----
"""


def _tar_bytes(entries, gz_name=None):
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode="w", format=tarfile.USTAR_FORMAT) as tar:
        for name, data, mode, is_dir in entries:
            info = tarfile.TarInfo(name)
            info.mode = mode
            info.mtime = 0
            info.uid = info.gid = 0
            if is_dir:
                info.type = tarfile.DIRTYPE
                tar.addfile(info)
            else:
                info.size = len(data)
                tar.addfile(info, io.BytesIO(data))
    if gz_name is None:
        return raw.getvalue()
    buf = io.BytesIO()
    with gzip.GzipFile(filename=gz_name, mode="wb", mtime=0, fileobj=buf) as gz:
        gz.write(raw.getvalue())
    return buf.getvalue()


def _make_package(signed=False):
    inner = _tar_bytes([
        ("server", b"", 0o777, True),
        ("server/MusicLibDoc", b"#!fake-elf\n", 0o666, False),
        ("ui", b"", 0o777, True),
        ("ui/config", b"{}", 0o666, False),
    ], gz_name="app.tgz")
    manifest = b"appname = Test\nversion = 1.0.0\nchecksum = %s\n" % (
        hashlib.md5(inner).hexdigest().encode()
    )
    entries = [
        ("app.tgz", inner, 0o666, False),
        ("cmd", b"", 0o777, True),
        ("cmd/main", b"#!/bin/bash\nexit 0\n", 0o666, False),
        ("cmd/install_init", b"#!/bin/bash\nexit 0\n", 0o666, False),
        ("config", b"", 0o777, True),
        ("config/privilege", b"{}", 0o666, False),
        ("manifest", manifest, 0o666, False),
    ]
    if signed:
        files = {name: data for name, data, _, is_dir in entries if not is_dir}
        files["manifest"] = manifest
        checksums = {
            "version": 1, "hash": "sha256",
            "files": [
                {"path": name, "sha256": hashlib.sha256(files[name]).hexdigest()}
                for name in sorted(files)
            ],
        }
        cs_bytes = json.dumps(checksums, separators=(",", ":")).encode()
        fp_hex = hashlib.sha256(
            ssl.PEM_cert_to_DER_cert(TEST_CERT_PEM.decode())
        ).hexdigest()
        n, _, d = fp._parse_rsa_private_key(TEST_KEY_PEM)
        message = (
            b"FNPACK-SIGNATURE-V1\n" + fp_hex.encode() + b"\n" + cs_bytes
        )
        signature = base64.b64encode(fp._rsa_sign_sha256(message, n, d)).decode()
        sig_bytes = json.dumps({
            "version": 1, "algorithm": "RSA-SHA256",
            "certificate_sha256": fp_hex, "signature": signature,
        }, separators=(",", ":")).encode()
        entries += [
            ("META-INF", b"", 0o777, True),
            ("META-INF/checksums.json", cs_bytes, 0o666, False),
            ("META-INF/signature.json", sig_bytes, 0o666, False),
            ("META-INF/developer.crt", TEST_CERT_PEM, 0o666, False),
        ]
    return _tar_bytes(entries, gz_name="Test.fpk")


def _read_package(path):
    with tarfile.open(path, "r:gz") as tar:
        members = tar.getmembers()
        files = {m.name: tar.extractfile(m).read() for m in members if m.isfile()}
        modes = {m.name: m.mode for m in members}
    return modes, files


def _read_inner(app_bytes):
    raw = gzip.decompress(app_bytes)
    with tarfile.open(fileobj=io.BytesIO(raw), mode="r:") as tar:
        return {m.name: m.mode for m in tar.getmembers()}


class RepairPermissionsTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.path = os.path.join(self.tmp, "Test.fpk")

    def tearDown(self):
        shutil.rmtree(self.tmp, ignore_errors=True)

    def test_unsigned_package_repairs_outer_and_inner_modes(self):
        with open(self.path, "wb") as fh:
            fh.write(_make_package(signed=False))
        self.assertTrue(fp.repair_fpk_permissions(self.path, fnpack=None))
        modes, files = _read_package(self.path)
        self.assertEqual(modes["cmd"], 0o755)
        self.assertEqual(modes["cmd/main"], 0o755)
        self.assertEqual(modes["cmd/install_init"], 0o755)
        self.assertEqual(modes["config"], 0o755)
        self.assertEqual(modes["manifest"], 0o644)
        inner_modes = _read_inner(files["app.tgz"])
        self.assertEqual(inner_modes["server/MusicLibDoc"], 0o755)
        self.assertEqual(inner_modes["ui/config"], 0o644)
        manifest = files["manifest"].decode()
        md5 = hashlib.md5(files["app.tgz"]).hexdigest()
        self.assertIn("checksum = " + md5, manifest)
        self.assertEqual(fp.verify_fpk_package(self.path), [])
        with open(self.path, "rb") as fh:
            before = fh.read()
        self.assertFalse(fp.repair_fpk_permissions(self.path, fnpack=None))
        with open(self.path, "rb") as fh:
            self.assertEqual(before, fh.read())

    def test_signed_package_updates_checksums_and_signature(self):
        with open(self.path, "wb") as fh:
            fh.write(_make_package(signed=True))
        appdata = os.path.join(self.tmp, "appdata")
        certdir = os.path.join(appdata, "fnpack", "certificates")
        os.makedirs(certdir, exist_ok=True)
        with open(os.path.join(certdir, "developer.key"), "wb") as fh:
            fh.write(TEST_KEY_PEM)
        old_appdata = os.environ.get("APPDATA")
        os.environ["APPDATA"] = appdata
        try:
            self.assertTrue(fp.repair_fpk_permissions(self.path, fnpack=None))
        finally:
            if old_appdata is None:
                os.environ.pop("APPDATA", None)
            else:
                os.environ["APPDATA"] = old_appdata

        modes, files = _read_package(self.path)
        self.assertEqual(modes["cmd/main"], 0o755)
        self.assertEqual(modes["META-INF/checksums.json"], 0o644)
        cs = json.loads(files["META-INF/checksums.json"].decode())
        for entry in cs["files"]:
            actual = hashlib.sha256(files[entry["path"]]).hexdigest()
            self.assertEqual(entry["sha256"], actual, entry["path"])
        manifest = files["manifest"].decode()
        self.assertIn("checksum = " + hashlib.md5(files["app.tgz"]).hexdigest(), manifest)
        self.assertEqual(
            _read_inner(files["app.tgz"])["server/MusicLibDoc"], 0o755
        )

        sig_obj = json.loads(files["META-INF/signature.json"].decode())
        fp_hex = hashlib.sha256(
            ssl.PEM_cert_to_DER_cert(TEST_CERT_PEM.decode())
        ).hexdigest()
        self.assertEqual(sig_obj["certificate_sha256"], fp_hex)
        message = (
            b"FNPACK-SIGNATURE-V1\n" + fp_hex.encode() + b"\n"
            + files["META-INF/checksums.json"]
        )
        n, e, _ = fp._parse_rsa_private_key(TEST_KEY_PEM)
        size = (n.bit_length() + 7) // 8
        digest_info = fp.SHA256_DIGEST_INFO + hashlib.sha256(message).digest()
        expected = b"\x00\x01" + b"\xff" * (size - len(digest_info) - 3) + b"\x00" + digest_info
        actual = pow(int.from_bytes(base64.b64decode(sig_obj["signature"]), "big"), e, n)
        self.assertEqual(actual.to_bytes(size, "big"), expected)
        self.assertEqual(fp.verify_fpk_package(self.path), [])


class PackageLayoutVerificationTest(unittest.TestCase):
    """打包后自检必须核对文件清单、版本/platform 与 checksums 覆盖。"""

    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.path = os.path.join(self.tmp, "Test.fpk")
        with open(self.path, "wb") as fh:
            fh.write(_make_package(signed=False))
        fp.repair_fpk_permissions(self.path, fnpack=None)
        self.outer = ["app.tgz", "manifest", "cmd/main", "cmd/install_init", "config/privilege"]
        self.inner = ["server/MusicLibDoc", "ui/config"]

    def tearDown(self):
        shutil.rmtree(self.tmp, ignore_errors=True)

    def test_expected_layout_matches_overlay_and_package(self):
        self.assertEqual(
            fp.verify_fpk_package(
                self.path,
                expected_outer=self.outer,
                expected_inner=self.inner,
                expected_version="1.0.0",
            ),
            [],
        )
        outer, inner = bf.expected_package_layout()
        self.assertIn("cmd/main", outer)
        self.assertIn("cmd/install_init", outer)
        self.assertIn("config/privilege", outer)
        self.assertIn("wizard/install", outer)
        self.assertIn("app.tgz", outer)
        self.assertEqual(sorted(inner), sorted([
            "server/MusicLibDoc",
            "ui/config",
            "ui/images/icon-64.png",
            "ui/images/icon-256.png",
        ]))
        self.assertFalse(any(name.endswith((".pyc", ".tmp", ".swp", "~")) for name in outer))

    def test_missing_and_extra_files_are_reported(self):
        problems = fp.verify_fpk_package(
            self.path,
            expected_outer=self.outer + ["cmd/missing"],
            expected_inner=self.inner + ["ui/images/missing.png"],
        )
        text = "\n".join(problems)
        self.assertIn("外层文件清单缺少：cmd/missing", text)
        self.assertIn("内层文件清单缺少：ui/images/missing.png", text)

        problems = fp.verify_fpk_package(
            self.path,
            expected_outer=[n for n in self.outer if n != "config/privilege"],
            expected_inner=["server/MusicLibDoc"],
        )
        text = "\n".join(problems)
        self.assertIn("外层文件清单多出：config/privilege", text)
        self.assertIn("内层文件清单多出：ui/config", text)

    def test_manifest_version_and_platform_are_checked(self):
        problems = fp.verify_fpk_package(
            self.path,
            expected_outer=self.outer,
            expected_inner=self.inner,
            expected_version="2.0.0",
            expected_platform="x86",
        )
        text = "\n".join(problems)
        self.assertIn("manifest version=1.0.0（应为 2.0.0）", text)
        self.assertIn("manifest platform=缺失（应为 x86）", text)

    def test_signed_checksums_must_cover_expected_outer_files(self):
        signed = os.path.join(self.tmp, "Signed.fpk")
        with open(signed, "wb") as fh:
            fh.write(_make_package(signed=True))
        # 该测试包故意保留 0666 权限，只核对清单/checksums 逻辑会报出未登记文件。
        problems = fp.verify_fpk_package(
            signed,
            expected_outer=self.outer + ["ICON.PNG"],
            expected_inner=self.inner,
        )
        self.assertIn("checksums 未登记文件：ICON.PNG", "\n".join(problems))


class LifecycleScriptTest(unittest.TestCase):
    """fpk/cmd/main 启停顺序回归：PID 文件不能在 socket 探活失败前删除。"""

    def test_stop_keeps_pid_until_socket_checks_and_start_rejects_untracked_socket(self):
        script = (
            Path(__file__).resolve().parent.parent / "fpk" / "cmd" / "main"
        ).read_text(encoding="utf-8")
        start_block = script.split("start)\n", 1)[1].split("stop)\n", 1)[0]
        stop_block = script.split("stop)\n", 1)[1].split("status)\n", 1)[0]

        # start 探活到本应用的 socket 时不能直接 exit 0，必须给出未追踪占用诊断。
        self.assertIn("未找到本应用进程", start_block)
        sock_alive_idx = start_block.index('if socket_alive "$SOCK"; then')
        self.assertNotIn("exit 0", start_block[sock_alive_idx:sock_alive_idx + 160])

        # stop 只有通过全部 socket 探活后才能删除 PID 文件。
        last_socket_err = stop_block.rfind("停止失败：socket $SOCK_TARGET")
        self.assertGreater(last_socket_err, 0)
        self.assertGreater(stop_block.rfind('rm -f "$PID_FILE"'), last_socket_err)


if __name__ == "__main__":
    unittest.main()