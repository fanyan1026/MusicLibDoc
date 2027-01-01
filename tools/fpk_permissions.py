#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""修复 fnpack 在 Windows 上打包时丢失的 Unix 权限并同步更新校验和签名。

fnpack.exe 在 Windows 上读取不到 Unix 执行位，会把包内普通文件写成 0666，
目录写成 0777；fnOS 安装阶段直接执行 cmd/install_init 等脚本，缺少执行位会失败。
这里只做最小修补：重写 tar 头里的 mode；若内层 app.tgz 的二进制权限也变了，
同步更新 manifest 的 app.tgz MD5、checksums.json 和 signature.json。
"""
import base64
import gzip
import hashlib
import io
import json
import os
import re
import ssl
import subprocess
import tarfile

SIGNATURE_PREFIX = b"FNPACK-SIGNATURE-V1\n"
SHA256_DIGEST_INFO = bytes.fromhex("3031300d060960864801650304020105000420")
MANIFEST_CHECKSUM_RE = re.compile(rb"(?m)^(checksum\s*=\s*)[0-9a-fA-F]+")


def _wanted_outer_mode(name):
    return 0o755 if name.startswith("cmd/") else 0o644


def _wanted_inner_mode(name):
    return 0o755 if name == "server/MusicLibDoc" else 0o644


def _normalize_tar(raw, file_mode):
    """重写 tar 中目录/文件的 mode；返回 (tar 字节, 是否有改动)。"""
    out = io.BytesIO()
    changed = False
    with tarfile.open(fileobj=io.BytesIO(raw), mode="r:") as src:
        members = src.getmembers()
        with tarfile.open(fileobj=out, mode="w", format=tarfile.USTAR_FORMAT) as dst:
            for member in members:
                want = 0o755 if member.isdir() else file_mode(member.name)
                data = None
                if member.isfile():
                    data = src.extractfile(member).read()
                elif not member.isdir():
                    raise SystemExit("FPK 内含不支持的条目类型：%s" % member.name)
                if member.mode != want:
                    member.mode = want
                    changed = True
                if data is not None:
                    member.size = len(data)
                member.pax_headers = {}
                dst.addfile(member, io.BytesIO(data) if data is not None else None)
    return out.getvalue(), changed


def _gzip_tar(raw, filename):
    buf = io.BytesIO()
    with gzip.GzipFile(filename=filename, mode="wb", mtime=0, fileobj=buf) as gz:
        gz.write(raw)
    return buf.getvalue()


def _read_tar_members(raw):
    with tarfile.open(fileobj=io.BytesIO(raw), mode="r:") as tar:
        members = tar.getmembers()
        files = {}
        for member in members:
            if member.isfile():
                files[member.name] = tar.extractfile(member).read()
    return members, files


def _find_signing_key(fnpack):
    key = None
    if fnpack:
        proc = subprocess.run(
            [fnpack, "cert", "status"], capture_output=True, text=True, errors="replace"
        )
        if proc.returncode == 0:
            m = re.search(r"(?m)^\s*Key:\s*(.+?)\s*$", proc.stdout)
            if m:
                key = m.group(1)
    candidates = [
        key,
        os.path.join(os.environ.get("APPDATA", ""), "fnpack", "certificates", "developer.key"),
        os.path.join(os.path.expanduser("~"), ".config", "fnpack", "certificates", "developer.key"),
    ]
    for item in candidates:
        if item and os.path.isfile(item):
            return item
    raise SystemExit(
        "打包权限已修正，但需要私钥同步更新签名；无法从 `fnpack cert status` 找到 developer.key。"
    )


def _der_item(data, pos=0):
    tag = data[pos]
    pos += 1
    length = data[pos]
    pos += 1
    if length & 0x80:
        n = length & 0x7F
        length = int.from_bytes(data[pos:pos + n], "big")
        pos += n
    end = pos + length
    if end > len(data):
        raise ValueError("DER 长度越界")
    return tag, data[pos:end], end


def _der_children(seq):
    pos = 0
    out = []
    while pos < len(seq):
        tag, val, pos = _der_item(seq, pos)
        out.append((tag, val))
    return out


def _parse_rsa_private_key(pem):
    """解析 PKCS#8 / PKCS#1 RSA 私钥，返回 (n, e, d)。仅用标准库。"""
    text = pem.decode("ascii")
    m = re.search(r"-----BEGIN ([A-Z ]+)-----(.*?)-----END \1-----", text, re.S)
    if not m:
        raise SystemExit("私钥不是有效的 PEM 格式")
    label = m.group(1)
    der = base64.b64decode("".join(m.group(2).split()))
    tag, seq, _ = _der_item(der, 0)
    if tag != 0x30:
        raise SystemExit("私钥不是有效的 DER SEQUENCE")
    if label == "PRIVATE KEY":
        children = _der_children(seq)
        if len(children) < 3 or children[2][0] != 0x04:
            raise SystemExit("私钥 PKCS#8 结构无法识别")
        tag2, inner, _ = _der_item(children[2][1], 0)
        if tag2 != 0x30:
            raise SystemExit("私钥内层不是 RSA SEQUENCE")
        rsa_seq = inner
    elif label == "RSA PRIVATE KEY":
        rsa_seq = seq
    else:
        raise SystemExit("私钥类型不受支持：%s（需要未加密的 RSA 私钥）" % label)
    ints = [int.from_bytes(val, "big") for tag, val in _der_children(rsa_seq) if tag == 0x02]
    if len(ints) < 4:
        raise SystemExit("RSA 私钥字段不完整")
    _, n, e, d = ints[:4]
    if n.bit_length() < 2048:
        raise SystemExit("RSA 私钥长度不足 2048 位")
    return n, e, d


def _rsa_sign_sha256(message, n, d):
    key_size = (n.bit_length() + 7) // 8
    t = SHA256_DIGEST_INFO + hashlib.sha256(message).digest()
    pad_len = key_size - len(t) - 3
    if pad_len < 8:
        raise SystemExit("RSA 私钥长度不足，无法完成 PKCS#1 v1.5 签名")
    block = b"\x00\x01" + b"\xff" * pad_len + b"\x00" + t
    sig_int = pow(int.from_bytes(block, "big"), d, n)
    return sig_int.to_bytes(key_size, "big")


def _resign(checksums_bytes, cert_pem, old_sig, key_path):
    cert_der = ssl.PEM_cert_to_DER_cert(cert_pem.decode("ascii"))
    fingerprint = hashlib.sha256(cert_der).hexdigest()
    if fingerprint != old_sig.get("certificate_sha256"):
        raise SystemExit("包内证书指纹与 signature.json 不一致，拒绝重新签名")
    with open(key_path, "rb") as fh:
        key_pem = fh.read()
    n, _, d = _parse_rsa_private_key(key_pem)
    message = SIGNATURE_PREFIX + fingerprint.encode("ascii") + b"\n" + checksums_bytes
    signature = base64.b64encode(_rsa_sign_sha256(message, n, d)).decode("ascii")
    new_sig = dict(old_sig)
    new_sig["signature"] = signature
    return json.dumps(new_sig, separators=(",", ":")).encode("utf-8")


def repair_fpk_permissions(path, fnpack=None):
    """修正 FPK 外层脚本与内层二进制权限，必要时更新校验和并重签。

    返回 True 表示发生了修复；Linux 上 fnpack 生成的正常包会返回 False。
    """
    with open(path, "rb") as fh:
        outer_raw = gzip.decompress(fh.read())
    members, files = _read_tar_members(outer_raw)
    if "app.tgz" not in files:
        raise SystemExit("FPK 缺少 app.tgz，无法修复权限")

    inner_raw = gzip.decompress(files["app.tgz"])
    fixed_inner_tar, inner_changed = _normalize_tar(inner_raw, _wanted_inner_mode)
    outer_changed = any(
        m.mode != (0o755 if m.isdir() else _wanted_outer_mode(m.name))
        for m in members
    )
    if not inner_changed and not outer_changed:
        return False

    if inner_changed:
        new_app = _gzip_tar(fixed_inner_tar, "app.tgz")
        files["app.tgz"] = new_app
        manifest = files["manifest"]
        new_manifest, count = MANIFEST_CHECKSUM_RE.subn(
            lambda m: m.group(1) + hashlib.md5(new_app).hexdigest().encode("ascii"),
            manifest,
            count=1,
        )
        if count != 1:
            raise SystemExit("manifest 缺少 checksum 字段，无法更新 app.tgz 校验值")
        files["manifest"] = new_manifest

        if "META-INF/checksums.json" in files:
            checksums = json.loads(files["META-INF/checksums.json"].decode("utf-8"))
            for entry in checksums.get("files", []):
                name = entry.get("path")
                if name in files and name != "META-INF/checksums.json":
                    entry["sha256"] = hashlib.sha256(files[name]).hexdigest()
            new_checksums = json.dumps(
                checksums, separators=(",", ":"), ensure_ascii=False
            ).encode("utf-8")
            files["META-INF/checksums.json"] = new_checksums

            if "META-INF/signature.json" in files:
                old_sig = json.loads(files["META-INF/signature.json"].decode("utf-8"))
                key_path = _find_signing_key(fnpack)
                files["META-INF/signature.json"] = _resign(
                    new_checksums, files["META-INF/developer.crt"], old_sig, key_path
                )

    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode="w", format=tarfile.USTAR_FORMAT) as dst:
        for member in members:
            data = files.get(member.name) if member.isfile() else None
            if data is not None:
                member.size = len(data)
            member.mode = 0o755 if member.isdir() else _wanted_outer_mode(member.name)
            member.pax_headers = {}
            dst.addfile(member, io.BytesIO(data) if data is not None else None)
    fixed = _gzip_tar(out.getvalue(), os.path.basename(path))
    tmp = path + ".repair"
    with open(tmp, "wb") as fh:
        fh.write(fixed)
    os.replace(tmp, path)
    return True


def _cert_rsa_public_key(cert_der):
    _, cert_seq, _ = _der_item(cert_der, 0)
    tbs = _der_children(cert_seq)[0][1]
    fields = _der_children(tbs)
    idx = 1 if fields[0][0] == 0xA0 else 0
    spki = fields[idx + 5][1]
    bit_string = _der_children(spki)[1][1]
    _, pub_seq, _ = _der_item(bit_string[1:], 0)
    values = _der_children(pub_seq)
    return int.from_bytes(values[0][1], "big"), int.from_bytes(values[1][1], "big")


def _compare_layout(label, expected, actual, problems, optional=()):
    missing = sorted(set(expected) - set(actual))
    extra = sorted(set(actual) - set(expected) - set(optional))
    if missing:
        problems.append("%s文件清单缺少：%s" % (label, ", ".join(missing)))
    if extra:
        problems.append("%s文件清单多出：%s" % (label, ", ".join(extra)))


def verify_fpk_package(
    path,
    expected_outer=None,
    expected_inner=None,
    expected_version=None,
    expected_platform=None,
    optional_inner=(),
):
    """校验包内文件清单、权限、manifest 元数据/app.tgz MD5、checksums 与签名；返回问题列表。

    expected_outer / expected_inner 传入期望的文件路径集合时，额外核对清单完全一致
    （外层允许 fnpack 签名附带的 META-INF 文件）；不传时保持旧的宽松模式。
    """
    problems = []
    with open(path, "rb") as fh:
        outer_raw = gzip.decompress(fh.read())
    members, files = _read_tar_members(outer_raw)
    for member in members:
        if not member.isdir() and not member.isfile():
            problems.append("外层包含不支持的条目类型：%s" % member.name)
        want = 0o755 if member.isdir() else _wanted_outer_mode(member.name)
        if member.mode != want:
            problems.append("外层权限 %s=%o（应为 %o）" % (member.name, member.mode, want))
    if "app.tgz" not in files or "manifest" not in files:
        return problems + ["缺少 app.tgz 或 manifest"]
    if expected_outer is not None:
        actual_outer = {
            m.name for m in members
            if m.isfile() and not m.name.startswith("META-INF/")
        }
        _compare_layout("外层", expected_outer, actual_outer, problems)

    inner_raw = gzip.decompress(files["app.tgz"])
    with tarfile.open(fileobj=io.BytesIO(inner_raw), mode="r:") as inner:
        inner_members = inner.getmembers()
    for member in inner_members:
        if not member.isdir() and not member.isfile():
            problems.append("内层包含不支持的条目类型：%s" % member.name)
        want = 0o755 if member.isdir() else _wanted_inner_mode(member.name)
        if member.mode != want:
            problems.append("内层权限 %s=%o（应为 %o）" % (member.name, member.mode, want))
    if expected_inner is not None:
        actual_inner = {m.name for m in inner_members if m.isfile()}
        _compare_layout("内层", expected_inner, actual_inner, problems, optional_inner)

    manifest = files["manifest"]
    if expected_version is not None:
        vm = re.search(rb"(?m)^version\s*=\s*(\S+)\s*$", manifest)
        if not vm or vm.group(1).decode("ascii", "replace") != expected_version:
            got = vm.group(1).decode("ascii", "replace") if vm else "缺失"
            problems.append("manifest version=%s（应为 %s）" % (got, expected_version))
    if expected_platform is not None:
        pm = re.search(rb"(?m)^platform\s*=\s*(\S+)\s*$", manifest)
        if not pm or pm.group(1).decode("ascii", "replace") != expected_platform:
            got = pm.group(1).decode("ascii", "replace") if pm else "缺失"
            problems.append("manifest platform=%s（应为 %s）" % (got, expected_platform))

    mm = re.search(rb"(?m)^checksum\s*=\s*([0-9a-fA-F]+)", manifest)
    if not mm:
        problems.append("manifest 缺少 checksum")
    elif mm.group(1).lower() != hashlib.md5(files["app.tgz"]).hexdigest().encode():
        problems.append("manifest checksum 与 app.tgz MD5 不一致")

    if "META-INF/checksums.json" in files:
        checksums = json.loads(files["META-INF/checksums.json"].decode("utf-8"))
        listed = set()
        for entry in checksums.get("files", []):
            name = entry.get("path")
            listed.add(name)
            if name not in files:
                problems.append("checksums 引用了缺失文件 %s" % name)
            elif hashlib.sha256(files[name]).hexdigest() != entry.get("sha256"):
                problems.append("checksums 哈希不一致 %s" % name)
        if expected_outer is not None:
            missing = sorted(set(expected_outer) - listed)
            if missing:
                problems.append("checksums 未登记文件：%s" % ", ".join(missing))
        if "META-INF/signature.json" in files and "META-INF/developer.crt" in files:
            sig_obj = json.loads(files["META-INF/signature.json"].decode("utf-8"))
            cert_der = ssl.PEM_cert_to_DER_cert(
                files["META-INF/developer.crt"].decode("ascii")
            )
            fingerprint = hashlib.sha256(cert_der).hexdigest()
            if fingerprint != sig_obj.get("certificate_sha256"):
                problems.append("证书指纹与 signature.json 不一致")
            message = (
                SIGNATURE_PREFIX + fingerprint.encode("ascii") + b"\n"
                + files["META-INF/checksums.json"]
            )
            n, e = _cert_rsa_public_key(cert_der)
            key_size = (n.bit_length() + 7) // 8
            t = SHA256_DIGEST_INFO + hashlib.sha256(message).digest()
            expected = b"\x00\x01" + b"\xff" * (key_size - len(t) - 3) + b"\x00" + t
            try:
                sig = base64.b64decode(sig_obj.get("signature", ""))
                actual = pow(int.from_bytes(sig, "big"), e, n).to_bytes(key_size, "big")
            except (ValueError, OverflowError):
                actual = b""
            if actual != expected:
                problems.append("signature.json 签名校验失败")
    return problems