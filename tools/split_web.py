#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""维护前端源码分段表 `CUTS`，并可按顶层函数边界重新切段。

分段表 `CUTS` 是这条链上的唯一真相：`tools/build_web.py` 用它的顺序生成
`web/native/`（每段一个 `.esm.js`），`tools/check_segment_deps.py` 也按它校验依赖。
拼接形态 `web/app.js` 已退场，不再是可重建的产物，所以本脚本的「重新切段」
只在手工改过 `CUTS`、需要按新切点重排 `web-src/` 时用一次：
先用 `python tools/build_web.py --classic` 生成一份临时的 `web/app.js`，
再执行下面的命令。

用法：
    python tools/split_web.py            # 按既定切点生成 web-src/NN-*.esm.js
    python tools/split_web.py --force    # 已存在 src 也覆盖
"""
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WEB = os.path.join(ROOT, "cmd", "musiclibdoc", "web")
APP = os.path.join(WEB, "app.js")
SRC = os.path.join(ROOT, "cmd", "musiclibdoc", "web-src")

# (段文件名, 该段的第一个顶层函数)。空字符串表示文件开头。
# 以 "@line:" 开头表示按「整行内容前缀」定位段起点（用于非函数开头的段）。
CUTS = [
    ("00-state.esm.js", ""),
    ("00-state2-schema.esm.js", "/* ---------------- 字段登记 ---------------- */"),
    ("01-core.esm.js", "@line:/* 乐库医生 MusicLibDoc 前端 */"),
    ("01a-theme.esm.js", ""),
    ("01b-platforms.esm.js", ""),
    ("02-library.esm.js", "loadConfig"),
    ("02a-library-stats.esm.js", "renderStats"),
    ("02b-library-tracks.esm.js", "statRowHtml"),
    ("02b1-library-track-stats.esm.js", "renderTrackResults"),
    ("02b2-library-dir-tracks.esm.js", "renderDirTracks"),
    ("02b3-library-tracks-load.esm.js", "ensureTracks"),
    ("03-dir-tree.esm.js", "albumOfTrack"),
    ("03a-dir-tags.esm.js", ""),
    ("03a1-dir-tags-form.esm.js", ""),
    ("03b-dir-tree-build.esm.js", "buildDirTree"),
    ("03b-dir-tree-norm.esm.js", "coreNormPath"),
    ("03b-dir-tree-render.esm.js", "renderDirTree"),
    ("03c-dir-tree-bind.esm.js", "bindDirTree"),
    ("04a-selection.esm.js", "updateSelInfo"),
    ("04b-main-render.esm.js", "renderMain"),
    ("04b1-category-counts.esm.js", "MENU_TABS"),
    ("04b2-category-menu.esm.js", "renderMenu"),
    ("04c-album-actions.esm.js", ""),
    ("04c-album-plan.esm.js", ""),
    ("04c1-fix-actions.esm.js", ""),
    ("04d1-tool-actions.esm.js", ""),
    ("04d1a-tool-views.esm.js", ""),
    ("04d2-album-badges.esm.js", "albumIssueTags"),
    ("05-album-detail.esm.js", "isNarrow"),
    ("05a-album-grid.esm.js", "viewAlbums"),
    ("05a0-album-actions.esm.js", "albumDetailPlan"),
    ("05a1-album-pager.esm.js", ""),
    ("05b-track-card.esm.js", ""),
    ("05b1-track-action-plan.esm.js", ""),
    ("06a-actions-core.esm.js", "trackById"),
    ("06a1-inline-lyrics.esm.js", ""),
    ("06b-download-fix.esm.js", "albumById"),
    ("06b0-download-row.esm.js", ""),
    ("06b1-download-preview.esm.js", "renderDownloadPreview"),
    ("06b1a-download-compare.esm.js", ""),
    ("06b2-download-fix-actions.esm.js", "downloadAlbums"),
    ("06b3-modal-jobs.esm.js", "trackModalJob"),
    ("06c-actions-album.esm.js", "resolveAlbums"),
    ("06d-actions-auto.esm.js", "confirmAlbumSuggestion"),
    ("06e1-version-search.esm.js", "versionSearchHtml"),
    ("06e2-unmatch.esm.js", "unmatchAlbum"),
    ("06e3-version-list.esm.js", ""),
    ("06e3-version-picker.esm.js", ""),
    ("06e4-version-pick.esm.js", "pickAlbumVersion"),
    ("07-modal.esm.js", "showModal"),
    ("07a-candidates.esm.js", "openCandidates"),
    ("07a1-candidate-cards.esm.js", ""),
    ("07b-meta-editor.esm.js", "previewTrack"),
    ("07b1-lyric-editor.esm.js", "openEditor"),
    ("07b2-cover-picker.esm.js", ""),
    ("07b3-meta-cover.esm.js", "metaCoverBlock"),
    ("07c-playback.esm.js", "playTrack"),
    ("07c1-playback-lyric.esm.js", "lyricHtml"),
    ("07c2-audio-diagnose.esm.js", "reportAudioError"),
    ("07c3-spectrum.esm.js", "openSpectrum"),
    ("08-jobs.esm.js", "fmtTimeCS"),
    ("08-jobs2-scan-slot.esm.js", "setScanBusy"),
    ("08a-job-detail.esm.js", ""),
    ("08a-job-result.esm.js", ""),
    ("08a1-job-modal.esm.js", "jobStatusText"),
    ("08a2-job-list.esm.js", ""),
    ("08b-job-watch.esm.js", "scheduleLibRefresh"),
    ("08b1-lib-refresh.esm.js", ""),
    ("08b1a-job-watch-error.esm.js", ""),
    ("09-settings.esm.js", "refreshData"),
    ("09a-tools.esm.js", "@line:/* 整理表单回填"),
    ("09a0-tools-categories.esm.js", "@line:/* ---------------- 地区类别表 ---------------- */"),
    ("09a1-tool-pages.esm.js", "openToolPage"),
    ("09a1a-tool-init.esm.js", "initOrganizeTool"),
    ("09a2-drawer.esm.js", "setDrawerOpen"),
    ("09a2-services.esm.js", "@line:/* 接口状态 / 体检 */"),
    ("09a2b-cookie-rows.esm.js", ""),
    ("09a2c-services-cookie.esm.js", ""),
    ("09a2d-services-cookie-check.esm.js", ""),
    ("09a3-services-net.esm.js", "renderNet"),
    ("09a4-cue.esm.js", "scanCue"),
    ("09a4a-cue-actions.esm.js", ""),
    ("09a5-tools-table.esm.js", ""),
    ("09b-organize.esm.js", "orgFormSnapshot"),
    ("09b0-organize-ops.esm.js", ""),
    ("09b1-organize-run.esm.js", "organizeOne"),
    ("09b2-organize-render.esm.js", "renderOrganizePreview"),
    ("09b3-organize-tags.esm.js", "openOrgAlbumTagEditor"),
    ("09b3a-org-tag-single.esm.js", ""),
    ("09b4-organize-labels.esm.js", "orgBadge"),
    ("09c-intake.esm.js", "@line:/* ---------------- 最近入库 ---------------- */"),
    ("09c0-intake-model.esm.js", "intakeItemById"),
    ("09c1-intake-detail.esm.js", ""),
    ("09c1-intake-render.esm.js", ""),
    ("09c2-intake-actions.esm.js", "initIntakeTool"),
    ("09c3-intake-tags.esm.js", "openIntakeTagEditor"),
    ("09c4-intake-mark.esm.js", "markIntake"),
    ("09d-regions.esm.js", "@line:/* ---------------- 命名风格：预设 + 反推 ---------------- */"),
    ("09d0-regions-rules.esm.js", "@line:/* 分类规则的文本格式：每行「目录 | 关键词,关键词 | 字形」，后两段可省。"),
    ("09d1-regions-view.esm.js", "@line:// ---- 分类层：地区缓存 ----"),
    ("09e0-config-payload.esm.js", "configSaveBody"),
    ("09e1-settings-save.esm.js", "saveConfig"),
    ("09e2-auto-modal.esm.js", "openAutoModal"),
    ("09f-about.esm.js", "loadVersion"),
    ("09g-settings-panels.esm.js", "cacheSectionVisible"),
    ("09g1-settings-autoscrape.esm.js", "loadAutoScrapeState"),
    ("09g2-settings-notify.esm.js", "notifyFormBody"),
    ("09g3-settings-dirprobe.esm.js", "scheduleDirProbe"),
    ("09g4-settings-cache-clear.esm.js", ""),
    ("09h-settings-drawer.esm.js", "fmtBytes"),
    ("09h1-settings-open.esm.js", "openDrawer"),
    ("10a-bind-menu.esm.js", "bindMenuActions"),
    ("10b1-events-main.esm.js", "bindMainEvents"),
    ("10b1a-events-tools.esm.js", "bindToolEvents"),
    ("10b2-events-settings.esm.js", "bindSettingsEvents"),
    ("10b3-events-jobs.esm.js", "bindJobsEvents"),
    ("10b4-bind-events.esm.js", "bindEvents"),
    ("99-boot.esm.js", ""),
]

FN = re.compile(r"^\s*(?:async\s+)?function\s+([A-Za-z0-9_]+)\s*\(")


def find_func_line(lines, name):
    for i, line in enumerate(lines):
        m = FN.match(line)
        if m and m.group(1) == name:
            return i
    return -1


def find_line(lines, prefix):
    for i, line in enumerate(lines):
        if line.startswith(prefix):
            return i
    return -1


def block_start(lines, idx):
    """把函数前的注释/空行一起划给本段，避免注释与函数被拆到两段。"""
    j = idx
    while j - 1 >= 0:
        prev = lines[j - 1]
        s = prev.strip()
        if s == "" or s.startswith("//") or s.startswith("/*") or s.startswith("*") or s.startswith("*/"):
            j -= 1
            continue
        break
    return j


def main():
    force = "--force" in sys.argv
    if not os.path.exists(APP):
        sys.exit(f"找不到 {APP}")
    with open(APP, "r", encoding="utf-8", newline="") as f:
        lines = f.read().splitlines(keepends=True)

    starts = []
    for name, first_fn in CUTS:
        if first_fn == "":
            starts.append(0)
            continue
        if first_fn.startswith("@line:"):
            i = find_line(lines, first_fn[len("@line:"):])
            if i < 0:
                sys.exit(f"切点行不存在：{first_fn}")
            starts.append(i)
            continue
        i = find_func_line(lines, first_fn)
        if i < 0:
            sys.exit(f"切点函数不存在：{first_fn}")
        starts.append(block_start(lines, i))
    starts.append(len(lines))

    for k in range(1, len(starts)):
        if starts[k] <= starts[k - 1]:
            sys.exit(f"切点顺序异常：{CUTS[k - 1][0]} / {CUTS[k][0]}")

    if os.path.isdir(SRC) and not force:
        existing = sorted(n for n in os.listdir(SRC) if n.endswith(".js"))
        sys.exit(f"{SRC} 已存在（{len(existing)} 个文件），需要覆盖请加 --force")

    os.makedirs(SRC, exist_ok=True)
    for idx, (name, _) in enumerate(CUTS):
        chunk = lines[starts[idx]:starts[idx + 1]]
        path = os.path.join(SRC, name)
        with open(path, "w", encoding="utf-8", newline="") as f:
            f.write("".join(chunk))
        print(f"{name:22s} {len(chunk):5d} 行")
    total = sum(starts[i + 1] - starts[i] for i in range(len(CUTS)))
    print(f"{'合计':22s} {total:5d} 行（原文件 {len(lines)} 行）")


if __name__ == "__main__":
    main()



