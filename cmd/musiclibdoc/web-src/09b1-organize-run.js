(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr, trOrganizeNote, trResponseWarning } = MLD.i18n;
const { orgFormSnapshot, jobFailText, orgDropItem, orgAlbumKey, orgCanPlace, previewOrganize, orgClearPreviewStale } = MLD.organize;

/* ---------------- 自动整理：执行 ----------------
 * 「开始整理」是这次唯一会真正动文件的入口。提交前必须确认，因为一旦勾了
 * 删源，文件就不在原处了（虽然可从「最近入库」撤销）。
 */
/* 手动入库：单条确认。目标路径以输入框里的为准，服务端会再校验
 * 「在库内 / 扩展名一致 / 源存在」；覆盖需要显式确认，只影响这一条。
 */
async function organizeOne(src, dst, overwrite, row) {
  const res = row ? row.querySelector(".org-res") : null;
  const btn = row ? row.querySelector("[data-orgsrc]") : null;
  const del = $("#cfgOrgDeleteSource") ? $("#cfgOrgDeleteSource").checked : true;
  if (btn) btn.disabled = true;
  if (res) { res.style.color = ""; res.textContent = tr("入库中…"); }
  try {
    const d = await api("/api/organize/one", {
      method: "POST",
      body: JSON.stringify({ src, dst, overwrite: !!overwrite, delete_source: del }),
    });
    if (d && d.status === "placed") {
      const extra = d.sidecars ? tr("，随行 {n} 个", { n: d.sidecars }) : "";
      if (res) res.textContent = tr("已入库") + extra;
      // 成功就移除这一行，避免同一首被点两次
      if (row) row.remove();
      // 预览数据也要同步：否则切左侧文件夹时旧数据会把这一行画回来。
      orgDropItem(src, del);
      if (d.integrity_warning) {
        toast(trResponseWarning(d, "integrity"), "warn");
      }
      // 文件已落位但账本没保存 = 这次入库没有撤销记录，不能说「完全成功」。
      // d.ledger_warning 只含原因（后端不再带「文件已入库，但」），这里统一补语气。
      if (d.ledger_warning) {
        toast(tr("已入库，但{warning}", { warning: trResponseWarning(d, "ledger") }), "warn");
      }
      // 手动入库会进待确认队列，侧栏数字要立刻更新。
      if (typeof MLD.intake?.loadIntakeQueue === "function") MLD.intake.loadIntakeQueue();
      return;
    }
    const why = (d && (trOrganizeNote(d) || d.status)) || tr("未入库");
    if (res) { res.style.color = "#a8720a"; res.textContent = tr("未入库：{why}", { why }); }
    if (btn) btn.disabled = false;
  } catch (err) {
    if (res) { res.style.color = "#c0392b"; res.textContent = tr("入库失败：{error}", { error: (err && err.message) || err }); }
    if (btn) btn.disabled = false;
  }
}

// 整张专辑入库：只处理目标路径可算、不会覆盖同名文件的行；缺标签/冲突跳过。
async function organizeAlbum(key, label, btn) {
  const all = ((S.orgPreviewData && S.orgPreviewData.items) || []).filter(it => orgAlbumKey(it) === key);
  const ok = all.filter(orgCanPlace);
  const skip = all.length - ok.length;
  if (!ok.length) {
    toast(tr("这张专辑没有可直接入库的曲目：先补标签或处理同名冲突"), "warn");
    return;
  }
  const del = $("#cfgOrgDeleteSource") ? $("#cfgOrgDeleteSource").checked : true;
  const ask = tr("整张入库「{label}」\n\n可入库 {n} 首{skipPart}。", {
    label,
    n: ok.length,
    skipPart: skip ? tr("，跳过 {skip} 首（缺标签或同名冲突）", { skip }) : "",
  })
    + (del ? tr("校验通过后会删除源文件（可在「最近入库」撤销）。") : tr("源文件保留。"))
    + tr("\n\n继续？");
  if (!window.confirm(ask)) return;
  if (btn) { btn.disabled = true; btn.textContent = tr("入库中 {done}/{total}", { done: 0, total: ok.length }); }
  let done = 0, fail = 0, warn = 0;
  let firstErr = "", firstWarn = "";
  for (const it of ok) {
    const rowBtn = Array.from(document.querySelectorAll("[data-orgsrc]"))
      .find(b => b.getAttribute("data-orgsrc") === it.src);
    const row = rowBtn ? rowBtn.closest("tr") : null;
    // 批量入库也按用户当场改过的目标路径走，不能用预览时的旧值把改动吞了。
    const dstInput = row ? row.querySelector(".org-dst") : null;
    const dst = dstInput ? dstInput.value.trim() : it.dst;
    if (!dst) { fail++; if (!firstErr) firstErr = tr("目标路径为空"); continue; }
    try {
      const d = await api("/api/organize/one", {
        method: "POST",
        body: JSON.stringify({ src: it.src, dst, overwrite: false, delete_source: del }),
      });
      if (d && d.status === "placed") {
        done++;
        if (d.integrity_warning || d.ledger_warning) {
          warn++;
          if (!firstWarn) firstWarn = trResponseWarning(d, "integrity") || trResponseWarning(d, "ledger");
        }
        if (row) row.remove();
        orgDropItem(it.src, del);
      } else {
        fail++;
        if (!firstErr) firstErr = (d && (trOrganizeNote(d) || d.status)) || tr("未入库");
      }
    } catch (e) {
      fail++;
      if (!firstErr) firstErr = (e && e.message) || tr("请求失败");
    }
    if (btn) btn.textContent = tr("入库中 {done}/{total}", { done: done + fail, total: ok.length });
  }
  if (btn) btn.textContent = tr("整张入库");
  if (typeof MLD.intake?.loadIntakeQueue === "function") MLD.intake.loadIntakeQueue();
  const failPart = fail ? tr("，失败 {n} 首（{error}）", { n: fail, error: firstErr }) : "";
  const warnPart = warn ? tr("，{n} 首已入库但有警告：{warning}", { n: warn, warning: firstWarn }) : "";
  const skipPart = skip ? tr("，跳过 {n} 首", { n: skip }) : "";
  toast(tr("「{label}」入库完成：成功 {done} 首{failPart}{warnPart}{skipPart}", {
    label, done, failPart, warnPart, skipPart,
  }), fail || warn ? "warn" : "ok");
  // 重新算一遍预览，避免分组头统计和行数对不上。
  previewOrganize();
}

async function runOrganize() {
  const body = $("#orgRunBody");
  const btn = $("#btnOrgRun");
  const snap = orgFormSnapshot();
  const del = snap.delete_source;
  // 确认框里直接写本次真正生效的目录和模板，避免「以为按新配置搬，其实按旧的」。
  const scope = tr("本次生效：待整理 {inbox} → 音乐库 {root}；模板 {template}。\n\n", {
    inbox: snap.inbox || tr("（未填）"),
    root: snap.root || tr("（未填）"),
    template: snap.template || tr("（默认）"),
  });
  const ask = scope + (del
    ? tr("将把「待整理」目录里的文件复制到音乐库，逐个校验可读后才删除源文件。\n\n每一条落位都会记进「最近入库」，可随时撤销。是否继续？")
    : tr("将把「待整理」目录里的文件复制到音乐库，源文件保留。是否继续？"));
  if (!window.confirm(ask)) return;
  if (body) body.innerHTML = "";
  if (btn) { btn.disabled = true; btn.textContent = tr("提交中…"); }
  try {
    const d = await api("/api/organize/run", {
      method: "POST",
      body: JSON.stringify({ delete_source: del, organize: snap }),
    });
    if (d && d.job) {
      if (body) body.innerHTML = `<div class="hint">${tr("已开始整理，进度见底部任务条；完成后这里会给出统计。")}</div>`;
      MLD.jobs.watchJob(d.job, false, (j) => {
        if (body) {
          body.innerHTML = j.status === "done"
            ? orgRunSummary(j)
            : `<div class="hint" style="color:#a8720a">${esc(jobFailText(j, tr("整理")))}</div>`;
        }
        // 文件已经被搬走（删源时源文件也不在了）。旧预览里的行不能再点，
        // 清掉缓存并重算一次，目录分组/数量才和磁盘一致。
        S.orgPreviewData = null;
        orgClearPreviewStale();
        MLD.intake.loadIntakeQueue();
        if (S.toolPage === "organize") previewOrganize();
      });
    }
  } catch (e) {
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("提交失败"))}</div>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("开始整理"); }
  }
}

function orgRunSummary(j) {
  const s = (j && j.summary) || {};
  const fail = (s.failed || 0) + (s.unknown || 0);
  const color = fail > 0 ? "color:#a8720a" : "";
  return `<div class="hint" style="${color}">${tr("落位 {placed} 首，跳过 {skipped} 首，失败 {failed} 首，待确认 {unknown} 首。明细见「最近入库」。", {
    placed: s.placed || 0,
    skipped: s.skipped || 0,
    failed: s.failed || 0,
    unknown: s.unknown || 0,
  })}</div>`;
}

/* 执行侧出口：只把真正动文件的入口挂到 MLD.organize。 */
Object.assign(MLD.organize, {
  organizeOne, organizeAlbum, runOrganize, orgRunSummary,
});
})(window.MLD = window.MLD || {});
