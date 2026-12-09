"""Go 版乐库医生 端到端自测：扫描 / 内嵌歌词写入（只留一份 LYRICS）/ 导出 / 报告"""
import json
import hashlib
import os
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
FF = os.environ.get("FFMPEG", "ffmpeg")
FFPROBE = os.environ.get("FFPROBE", "ffprobe")
EXE = os.environ.get("MUSICLIBDOC_BIN", os.path.join(ROOT, "build", "MusicLibDoc"))
BASE = os.path.join(tempfile.gettempdir(), "ldgo")
LIB = os.path.join(BASE, "lib")
DATA = os.path.join(BASE, "data")
PORT = 18899
API = "http://127.0.0.1:%d" % PORT
PASSWORD = "test1234"

RESULT = []


def check(name, cond, detail=""):
    RESULT.append((name, bool(cond), detail))
    print(("PASS " if cond else "FAIL ") + name + ((" | " + str(detail)) if detail else ""))


def ff(*args):
    p = subprocess.run([FF, "-y", "-hide_banner", "-loglevel", "error"] + list(args),
                       capture_output=True, text=True, encoding="utf-8", errors="replace")
    if p.returncode != 0:
        raise RuntimeError(p.stderr)
    return p


def tags_of(path):
    p = subprocess.run([FFPROBE, "-hide_banner", "-loglevel", "error", "-show_entries",
                        "format_tags", "-of", "json", path],
                       capture_output=True, text=True, encoding="utf-8", errors="replace")
    d = json.loads(p.stdout or "{}")
    return (d.get("format") or {}).get("tags") or {}


def lyric_keys(tags):
    skip = ("lyricist", "lyric_writer", "lyric-writer")
    return [k for k in tags if "lyric" in k.lower() and k.lower() not in skip]


class Client:
    def __init__(self):
        self.cookie = ""

    def req(self, path, payload=None, method=None, raw=False):
        url = API + path
        data = None
        headers = {}
        if payload is not None:
            data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
            headers["Content-Type"] = "application/json"
        if self.cookie:
            headers["Cookie"] = self.cookie
        r = urllib.request.Request(url, data=data, headers=headers, method=method or ("POST" if data else "GET"))
        try:
            resp = urllib.request.urlopen(r, timeout=60)
            body = resp.read()
            sc = resp.headers.get("Set-Cookie")
            if sc and "ld_sess" in sc:
                self.cookie = sc.split(";")[0]
            if raw:
                return resp.status, body
            return resp.status, json.loads(body.decode("utf-8"))
        except urllib.error.HTTPError as e:
            b = e.read()
            try:
                return e.code, json.loads(b.decode("utf-8"))
            except Exception:
                return e.code, {"raw": b.decode("utf-8", "replace")}

    def wait_job(self, job_id, timeout=180):
        t0 = time.time()
        last = None
        while time.time() - t0 < timeout:
            st, d = self.req("/api/job?id=" + str(job_id))
            last = d.get("job", d)
            if last.get("status") in ("done", "error", "cancelled"):
                return last
            time.sleep(0.4)
        return last


def build_library():
    if os.path.isdir(BASE):
        shutil.rmtree(BASE, ignore_errors=True)
    album = os.path.join(LIB, "周深", "光亮")
    os.makedirs(album, exist_ok=True)
    os.makedirs(DATA, exist_ok=True)
    a1 = os.path.join(album, "01 光亮.flac")
    a2 = os.path.join(album, "02 测试曲.flac")
    for p, title, no in ((a1, "光亮", "1"), (a2, "测试曲", "2")):
        ff("-f", "lavfi", "-i", "sine=frequency=440:duration=22", "-ar", "44100",
           "-metadata", "title=" + title, "-metadata", "artist=周深",
           "-metadata", "album=光亮", "-metadata", "tracknumber=" + no,
           "-metadata", "LYRICS=[00:00.00]原有歌词一\n[00:05.00]原有歌词二",
           "-metadata", "UNSYNCEDLYRICS=旧的未同步歌词",
           "-metadata", "CUSTOM_LYRIC_NOTE=自定义里带 lyric 字样的字段",
           "-metadata", "lyricist=某某作词",
           p, "-c:a", "flac")
    lrc2 = os.path.join(album, "02 测试曲.lrc")
    with open(lrc2, "w", encoding="utf-8") as f:
        f.write("[00:00.10]第一句中文歌词\n[00:04.50]第二句中文歌词\n[00:09.00]第三句中文歌词\n")
    cfg = {
        "music_dirs": [LIB],
        "username": "admin",
        "access_token": PASSWORD,
        "providers": {"lrclib": True, "netease": True, "qq": True},
        "auto_backup": False,
        "min_match_score": 65,
        "skip_hidden": True,
        "exclude_dirs": [],
        "lrclib": {"base": "https://lrclib.net"},
        "net": {"timeout": 8},
        "rename_audio_with_lrc": False,
        "write_instrumental_lrc": False,
        "jobs": {"max_parallel": 2},
    }
    with open(os.path.join(DATA, "config.json"), "w", encoding="utf-8") as f:
        json.dump(cfg, f, ensure_ascii=False, indent=1)
    return a1, a2, lrc2


def main():
    a1, a2, lrc2 = build_library()
    proc = subprocess.Popen([EXE, "--port", str(PORT), "--data-dir", DATA],
                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    try:
        c = Client()
        st, d = 0, {}
        for _ in range(60):
            try:
                st, d = c.req("/api/health")
                if st == 200:
                    break
            except Exception:
                time.sleep(0.3)
        check("health 免登录可访问", st == 200 and d.get("platform") == "go", d)

        st, d = c.req("/api/library")
        check("未登录访问 /api/library 被拒", st == 401, d)
        st, d = c.req("/api/login", {"username": "admin", "password": "wrong"})
        check("错误密码 401", st == 401, d)
        st, d = c.req("/api/login", {"username": "admin", "password": PASSWORD})
        check("正确账号密码登录成功", st == 200 and d.get("ok"), d)

        st, d = c.req("/api/scan", {"full": True})
        check("扫描任务已创建", st == 200 and ("id" in d or "id" in (d.get("job") or {})), str(d)[:160])
        job = c.wait_job(d.get("id") or d.get("job", {}).get("id"))
        check("扫描完成", job.get("status") == "done", job.get("stage"))

        st, d = c.req("/api/status")
        stats = d.get("stats") or {}
        check("曲库中识别到 2 首", stats.get("tracks") == 2, stats)

        st, d = c.req("/api/library")
        albums = d.get("albums") or []
        check("专辑视图非空", len(albums) >= 1, len(albums))
        if albums:
            check("专辑内 2 首", len(albums[0].get("track_ids") or []) == 2, albums[0].get("track_ids"))
            check("专辑艺人按标签识别为周深", albums[0].get("artist") == "周深", albums[0].get("artist"))
            check("歌手分组不是兜底的「其他」",
                  [a.get("name") for a in (d.get("artists") or [])] != ["其他"],
                  [a.get("name") for a in (d.get("artists") or [])])

        st, d = c.req("/api/tracks")
        tracks = d.get("tracks") or []
        check("track 视图带 inline_key", all("inline_key" in t for t in tracks), [t.get("inline_key") for t in tracks])
        t1 = next((t for t in tracks if str(t.get("name", "")).startswith("01")), None)
        t2 = next((t for t in tracks if str(t.get("name", "")).startswith("02")), None)
        check("曲目 01 存在", t1 is not None, [t.get("name") for t in tracks])
        check("曲目 02 有外挂 lrc", bool(t2 and t2.get("lrc_path")), t2 and t2.get("lrc_path"))
        check("曲目 01 无外挂 lrc", bool(t1 and not t1.get("lrc_path")), t1 and t1.get("lrc_path"))
        check("内嵌歌词字段被识别为 LYRICS", bool(t2) and str(t2.get("inline_key", "")).upper() == "LYRICS",
              t2 and t2.get("inline_key"))

        st, d = c.req("/api/lyrics?track=" + str(t2["id"]))
        check("/api/lyrics 读出歌词行", len(d.get("lines") or []) >= 3, len(d.get("lines") or []))
        check("/api/lyrics 带 play/duration/meta", "play" in d and "duration" in d and "meta" in d, list(d))

        # 写入内嵌：02 用外挂 lrc 覆盖音频里的歌词，其它含 LYRIC 的字段必须全部清掉
        st, d = c.req("/api/fix", {"ids": [t2["id"]], "force_actions": ["write_inline_lyrics"],
                                  "force": True, "overwrite": True, "dry_run": False})
        job = c.wait_job(d.get("id") or d.get("job", {}).get("id"))
        check("写入内嵌任务完成", job.get("status") == "done", job.get("stage"))
        sum_ = job.get("summary") or {}
        check("写入内嵌已应用 1 首", len(sum_.get("applied") or []) == 1, sum_)
        tags = tags_of(a2)
        lyr_keys = lyric_keys(tags)
        check("音频里只剩一个含 lyric 的字段", len(lyr_keys) == 1, list(tags))
        check("只剩的字段名是 LYRICS", lyr_keys and lyr_keys[0].upper() == "LYRICS", lyr_keys)
        lyr = tags.get("LYRICS") or tags.get("lyrics") or ""
        check("LYRICS 内容来自外挂 lrc", "第一句中文歌词" in lyr, lyr[:80])
        check("作词人字段 lyricist 未被误删", any(k.lower() == "lyricist" for k in tags), list(tags))
        check("CUSTOM_LYRIC_NOTE 已清除", not any(k.lower() == "custom_lyric_note" for k in tags), list(tags))
        check("UNSYNCEDLYRICS 已清除", not any(k.lower() == "unsyncedlyrics" for k in tags), list(tags))

        # 01：只有内嵌没有外挂 lrc，写入内嵌会先导出再统一成一份
        st, d = c.req("/api/fix", {"ids": [t1["id"]], "force_actions": ["write_inline_lyrics"],
                                  "force": True, "overwrite": True, "dry_run": False})
        job = c.wait_job(d.get("id") or d.get("job", {}).get("id"))
        sum_ = job.get("summary") or {}
        check("无外挂 lrc 时写入内嵌会先导出再写入", len(sum_.get("applied") or []) == 1, str(sum_)[:200])
        k01 = lyric_keys(tags_of(a1))
        check("01 写入后同样只剩一份 LYRICS", len(k01) == 1 and k01[0].upper() == "LYRICS", k01)

        # 预检模式不能动文件：只比大小会漏掉“等长改写”，再比内容哈希。
        before = os.path.getsize(a2)
        with open(a2, "rb") as _f:
            before_hash = hashlib.sha256(_f.read()).hexdigest()
        st, d = c.req("/api/fix", {"ids": [t2["id"]], "force_actions": ["write_inline_lyrics"],
                                  "force": True, "overwrite": True, "dry_run": True})
        job = c.wait_job(d.get("id") or d.get("job", {}).get("id"))
        with open(a2, "rb") as _f:
            after_hash = hashlib.sha256(_f.read()).hexdigest()
        check("预检不写文件", os.path.getsize(a2) == before and after_hash == before_hash
              and job.get("status") == "done", os.path.getsize(a2))

        st, d = c.req("/api/preview?track_id=" + str(t2["id"]))
        check("/api/preview 返回 lrc_info", bool((d.get("lrc_info") or {}).get("encoding")), d.get("lrc_info"))

        st, d = c.req("/api/lrc/edit?track_id=" + str(t2["id"]))
        check("/api/lrc/edit 返回文本", "第一句中文歌词" in (d.get("text") or ""), (d.get("text") or "")[:60])

        st, d = c.req("/api/lrc/save", {"id": t2["id"], "dry_run": False,
                                        "text": "[00:00.10]改过的第一句\n[00:05.00]改过的第二句\n"})
        check("/api/lrc/save 保存成功", st == 200 and "message" in d, d)
        with open(lrc2, "r", encoding="utf-8") as f:
            check("改过的内容真的写进 .lrc", "改过的第一句" in f.read())

        st, body = c.req("/api/report", raw=True)
        check("/api/report 返回 CSV", st == 200 and b"\xef\xbb\xbf" in body[:10], body[:40])

        st, d = c.req("/api/jobs")
        check("/api/jobs 列表可用", st == 200 and "running" in d and "queued" in d, list(d)[:6])

        st, d = c.req("/api/sources")
        srcs = d.get("sources") or {}
        check("/api/sources 返回三个平台状态", len([k for k in srcs if k in ("lrclib", "netease", "qq")]) == 3, list(srcs))

        st, body = c.req("/api/audio?track=" + str(t2["id"]), raw=True)
        check("/api/audio 可读取", st == 200 and len(body) > 0, len(body))

        st, body = c.req("/index.html", raw=True)
        check("首页可访问（内嵌静态资源）", st == 200 and b"<html" in body.lower(), st)
        st, body = c.req("/ui-icon.png", raw=True)
        check("图标可访问", st == 200 and body[:4] == b"\x89PNG", st)
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except Exception:
            proc.kill()

    fails = [r for r in RESULT if not r[1]]
    print("\n总计 %d 项，通过 %d，失败 %d" % (len(RESULT), len(RESULT) - len(fails), len(fails)))
    if fails:
        for n, _, dt in fails:
            print("FAILED:", n, "|", dt)
        sys.exit(1)


if __name__ == "__main__":
    main()
