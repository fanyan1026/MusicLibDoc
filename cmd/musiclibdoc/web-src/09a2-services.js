(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr, trApiItem, apiErrTexts } = MLD.i18n;
/* 接口状态 / 体检 */
const SRC_STATE = {
  ok: { text: tr("正常"), cls: "ok" },
  empty: { text: tr("无结果"), cls: "warn" },
  degraded: { text: tr("被风控降级"), cls: "bad" },
  down: { text: tr("不可用"), cls: "bad" },
  warn: { text: tr("受限"), cls: "warn" },
  unknown: { text: tr("未检测"), cls: "" },
};

function renderSourceHealth(d) {
  const box = $("#srcHealth");
  if (!box) return;
  const list = (d && d.sources) || {};
  const names = Object.keys(list);
  if (!names.length) { box.innerHTML = `<span class="muted">${tr("尚未检测")}</span>`; return; }
  box.innerHTML = names.map(n => {
    const s = list[n] || {};
    const st = SRC_STATE[s.state] || SRC_STATE.unknown;
    const when = s.ts ? new Date(s.ts * 1000).toLocaleTimeString() : "";
    return `<div class="src-row">
      <span class="src-name">${esc(n)}</span>
      <span class="src-tag ${st.cls}">${st.text}</span>
      <span class="src-msg">${esc(trApiItem({ code: s.message_code, params: s.message_params, message: s.message }))}</span>
      <span class="src-time">${esc(when)}</span>
    </div>`;
  }).join("");
}

async function loadSourceHealth(probe) {
  const box = $("#srcHealth");
  if (probe && box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在请求三个源…")}</span>`;
  try {
    const d = await api("/api/sources" + (probe ? "?probe=1" : ""));
    renderSourceHealth(d);
    if (probe) {
      const sample = d.sample || {};
      toast(tr("体检完成：网易云 {netease} 条，QQ {qq} 条，QQ 歌词{status}", {
        netease: sample.netease || 0,
        qq: sample.qq || 0,
        status: sample.qq_lyric ? tr("正常") : tr("失败"),
      }));
    }
  } catch (e) {
    if (box) box.innerHTML = `<span class="muted">${tr("检测失败：{error}", { error: esc(e.message) })}</span>`;
  }
}

/* Cookie 保存状态：GET 不回显明文，只回传是否已保存 + 字符数 */
function renderCookieSaved() {
  const c = (S.config || {}).cookies || {};
  const set = c.set || {}, sizes = c.len || {};
  [["Netease", "netease", "MUSIC_U=...; __csrf=...; os=pc"],
   ["Qq", "qq", "uin=...; qm_keyst=...; qqmusic_key=..."]].forEach(([suffix, key, sample]) => {
    const badge = $("#ckSaved" + suffix);
    const input = $("#cfgCookie" + suffix);
    const btn = $("#ckClear" + suffix);
    const on = !!set[key + "_set"];
    const n = Number(sizes[key]) || 0;
    if (badge) {
      badge.className = "ck-saved " + (on ? "on" : "off");
      badge.textContent = on ? tr("✓ 已保存（{n} 字符，明文不回显）", { n }) : tr("未保存");
    }
    if (input) input.placeholder = on ? tr("留空 = 沿用已保存的 Cookie；粘贴新值可覆盖") : sample;
    if (btn) {
      btn.style.display = on ? "" : "none";
      btn.dataset.armed = "";
      btn.classList.remove("armed");
      btn.textContent = tr("清除已保存");
    }
  });
}

/* 失效的 Cookie 需要显式清除：留空保存是「保留」语义，清空输入框并不会删除 */
async function clearCookie(platform, suffix, btn) {
  if (btn && btn.dataset.armed !== "1") {
    btn.dataset.armed = "1";
    btn.classList.add("armed");
    btn.textContent = tr("再点一次确认清除");
    setTimeout(() => {
      if (!btn.isConnected) return;
      btn.dataset.armed = "";
      btn.classList.remove("armed");
      btn.textContent = tr("清除已保存");
    }, 4000);
    return;
  }
  const label = platform === "netease" ? tr("网易云") : tr("QQ 音乐");
  try {
    await api("/api/config", { method: "POST", body: JSON.stringify({ cookies: { clear: [platform] } }) });
  } catch (e) {
    toast(tr("清除失败：{error}", { error: e.message || "" }), "err");
    return;
  }
  // 提交已成功，回读失败不能再报「清除失败」——否则用户会以为没清掉而重复操作。
  let readbackErr = null;
  try { S.config = await api("/api/config"); } catch (e) { readbackErr = e; }
  const input = $("#cfgCookie" + suffix);
  if (input) input.value = "";
  renderCookieSaved();
  invalidateCookieState(suffix);
  toast(readbackErr
    ? tr("{label} Cookie 已清除，但回读配置失败，请刷新页面确认", { label })
    : tr("{label} Cookie 已清除，该平台将退回匿名访问", { label }), readbackErr ? "warn" : "ok");
}

/* Cookie 登录态检测 */
const COOKIE_STATE = {
  ok: { text: tr("有效"), cls: "ok" },
  bad: { text: tr("失效"), cls: "bad" },
  warn: { text: tr("受限"), cls: "warn" },
  unset: { text: tr("未填写"), cls: "warn" },
  unknown: { text: tr("未检测"), cls: "" },
};

function renderCookieState(suffix, d) {
  const box = $("#cookieState" + suffix);
  if (!box) return;
  if (!d) {
    box.innerHTML = `<span class="muted">${tr("未检测")}</span>`;
    return;
  }
  const st = COOKIE_STATE[d.state] || COOKIE_STATE.unknown;
  const when = d.ts ? new Date(d.ts * 1000).toLocaleTimeString() : "";
  box.innerHTML = `<span class="src-tag ${st.cls}">${st.text}</span>` +
    `<span class="src-msg">${esc(trApiItem({ code: d.message_code, params: d.message_params, message: d.message }))}</span>` +
    (when ? `<span class="src-time">${esc(when)}</span>` : "");
}

let cookieCheckTimer = 0;
let cookieCheckSeq = 0;

function invalidateCookieState(suffix) {
  cookieCheckSeq++;
  clearTimeout(cookieCheckTimer);
  renderCookieState(suffix, null);
}

function scheduleCookieCheck() {
  clearTimeout(cookieCheckTimer);
  cookieCheckTimer = setTimeout(checkCookies, 500);
}

async function checkCookies() {
  clearTimeout(cookieCheckTimer);
  const seq = ++cookieCheckSeq;
  const net = $("#cfgCookieNetease").value.trim();
  const qq = $("#cfgCookieQq").value.trim();
  const payload = {};
  // 输入框为空时不要传空串：后端会沿用 config.json 里已保存的 Cookie。
  // 保存后输入框不回显明文，若把空串传过去，检测会误报「未填写」，
  // 让人误以为 Cookie 没保存上。只有粘贴了新值才用它做临时检测。
  if (net) payload.netease = net;
  if (qq) payload.qq = qq;
  ["Netease", "Qq"].forEach(k => {
    const box = $("#cookieState" + k);
    if (box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在检测登录态…")}</span>`;
  });
  try {
    const d = await api("/api/cookie/check", {
      method: "POST", body: JSON.stringify(payload)
    });
    if (seq !== cookieCheckSeq) return;
    renderCookieState("Netease", d.netease);
    renderCookieState("Qq", d.qq);
  } catch (e) {
    if (seq !== cookieCheckSeq) return;
    ["Netease", "Qq"].forEach(k => {
      const box = $("#cookieState" + k);
      if (box) box.innerHTML = `<span class="src-tag bad">${tr("失败")}</span><span class="src-msg">${esc(e.message)}</span>`;
    });
  }
}


/* 网络诊断：DNS / TCP / TLS / HTTP 分层结果 */
function renderNet(d) {
  const box = $("#netResult");
  if (!box) return;
  const rows = d.rows || [];
  const cell = (o, okText) => {
    if (!o) return '<span class="muted">—</span>';
    return o.ok ? `<span class="ok">${okText} ${o.ms}ms</span>` : `<span class="bad">${esc((o.err || tr("失败")).slice(0, 46))}</span>`;
  };
  box.innerHTML = `<div class="hint" style="margin-bottom:10px">${esc(trApiItem({ code: d.verdict_code, params: d.verdict_params, message: d.verdict }))}</div>
    <table class="net-table"><thead><tr>
      <th>${tr("域名")}</th><th>IPv4</th><th>TCP4</th><th>TLS4</th><th>TCP6</th><th>HTTPS</th>
    </tr></thead><tbody>${rows.map(r => `<tr>
      <td>${esc(r.host)}</td>
      <td class="muted">${esc((r.ipv4 || []).join(", ").slice(0, 40))}</td>
      <td>${cell(r.tcp4, tr("通"))}</td>
      <td>${cell(r.tls4, tr("握手"))}</td>
      <td>${cell(r.tcp6, tr("通"))}</td>
      <td>${cell(r.http, "HTTP")}</td>
    </tr>`).join("")}</tbody></table>`;
}

async function runNetprobe() {
  const box = $("#netResult");
  if (box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在分层探测各域名（最多约 20 秒）…")}</span>`;
  try {
    const d = await api("/api/netprobe");
    renderNet(d);
  } catch (e) {
    if (box) box.innerHTML = `<span class="muted">${tr("诊断失败：{error}", { error: esc(e.message) })}</span>`;
  }
}

async function lookupArtistAliases() {
  const btn = $("#btnArtistLookup");
  const info = $("#artistLookupInfo");
  if (!btn || !info) return;
  btn.disabled = true;
  btn.textContent = tr("查询中…");
  info.innerHTML = `<span class="muted">${tr("正在逐个查询网易云歌手搜索，歌手多时需要一会儿…")}</span>`;
  try {
    // 联网查询最多 120 秒，改为后台任务避免网关 504；结果从 job.summary 取回。
    const d = await MLD.actions.runQueryJob(api("/api/artist-aliases/suggest", { method: "POST", body: "{}" }), tr("联网查询歌手别名"));
    if (d.__error__) throw new Error(d.__error__);
    const box = $("#cfgArtistAliases");
    const existing = new Set(box.value.split("\n").map(s => s.trim()).filter(Boolean));
    const add = [];
    (d.groups || []).forEach(g => (g.lines || []).forEach(line => {
      if (!existing.has(line)) { existing.add(line); add.push(line); }
    }));
    if (add.length) {
      box.value = (box.value.trim() ? box.value.trim() + "\n" : "") + add.join("\n");
    }
    const extra = d.truncated ? tr("；另有 {n} 位歌手未查询，可分批处理", { n: d.truncated }) : "";
    const firstErr = apiErrTexts(d, 1)[0] || "";
    const errText = firstErr ? tr("；首个错误：{error}", { error: firstErr }) : "";
    const note = trApiItem({ error_code: d.note_code, error_params: d.note_params, error: d.note });
    info.innerHTML = `<span class="${add.length ? "ok" : "muted"}">${esc(note)}${extra}${esc(errText)}。${add.length ? tr("已填入 {n} 条别名草稿，确认无误后点「保存设置」，再重新扫描音乐库。", { n: add.length }) : tr("没有新的可确定别名。")}</span>`;
  } catch (e) {
    info.innerHTML = `<span class="bad">${tr("查询失败：{error}", { error: esc(e.message) })}</span><br><button class="btn small ghost" id="aliasRetry">${tr("重试查询")}</button>`;
    const retry = $("#aliasRetry");
    if (retry) retry.addEventListener("click", lookupArtistAliases);
  } finally {
    btn.disabled = false;
    btn.textContent = tr("开始查询");
  }
}

/* ---------------- CUE 处理：整轨 → 分轨；一轨一文件 → 补标签 + 改名 ----------------
 * 单 FILE 的 cue 是整轨，按时间点摊开；
 * 多 FILE 的 cue（一轨一个文件）本来就分好了，只按 cue 补标签、改名，文件留在原地，
 * 之后统一走「预览整理」按标签入库。
 */
async function scanCue() {
  const body = $("#cueBody");
  const btn = $("#btnCueScan");
  S.cueData = null;
  MLD.tools.renderToolFolders();
  if (body) body.innerHTML = `<div class="hint">${tr("正在扫描待整理目录里的 cue…")}</div>`;
  if (btn) { btn.disabled = true; btn.textContent = tr("扫描中…"); }
  try {
    const d = await api("/api/cue/list");
    renderCueList(d);
  } catch (e) {
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("扫描失败"))}</div>`;
    S.cueData = { items: [], failed: true };
    MLD.tools.renderToolFolders();
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("扫描待整理目录"); }
  }
}

function renderCueList(d) {
  const body = $("#cueBody");
  if (!body) return;
  S.cueData = d;
  const all = d.items || [];
  MLD.tools.renderToolFolders();
  const items = MLD.tools.toolFilteredItems(d, "cue");
  if (!all.length) {
    body.innerHTML = tr("待整理目录里没有 .cue。把「整轨音频 + 同名 cue」放进待整理目录后再扫描。");
    return;
  }
  if (!items.length) {
    body.innerHTML = tr("这个文件夹里没有可处理的 .cue。");
    return;
  }
  let html = '';
  for (const it of items) {
    if (it.error) {
      html += `<div class="hint" style="color:#a8720a">⚠ ${esc(it.name)}：${esc(trApiItem(it))}</div>`;
      continue;
    }
    if (it.mode === "tag") {
      // 一轨一个文件：不分割，补标签 + 改名，原地不动。
      html += `<div class="hint" style="margin-top:8px">${esc(it.name)} · ${esc(it.album || "")}` +
        `${it.artist ? " / " + esc(it.artist) : ""} · <b>${it.tracks}</b> ${tr("轨")} · ` +
        `<span style="color:#2f6b2f">${tr("一轨一个文件，不需要分割")}</span></div>` +
        `<div style="display:flex;gap:8px;align-items:center;margin:4px 0 0">` +
        `<button class="mini" data-cuetag="${esc(it.cue)}">${tr("补标签 + 改名")}</button>` +
        `<span class="hint org-res"></span></div>`;
      continue;
    }
    const audio = (it.audio || "").replace(/\\/g, "/").split("/").pop();
    html += `<div class="hint" style="margin-top:8px">${esc(it.name)} · ${esc(it.album || "")}` +
      `${it.artist ? " / " + esc(it.artist) : ""} · <b>${it.tracks}</b> ${tr("轨")} · ${tr("整轨 {audio}", { audio: esc(audio) })}</div>` +
      `<div style="display:flex;gap:8px;align-items:center;margin:4px 0 0">` +
      `<input class="org-dst cue-out" spellcheck="false" style="flex:1" value="${esc(it.out_dir || "")}" title="${tr("输出目录")}">` +
      `<button class="mini" data-cuesplit="${esc(it.cue)}" data-cueaudio="${esc(it.audio)}">${tr("分割")}</button>` +
      `<span class="hint org-res"></span></div>`;
  }
  body.innerHTML = html;
}

async function tagCue(btn) {
  const cue = btn.getAttribute("data-cuetag");
  const row = btn.parentElement;
  const res = row ? row.querySelector(".org-res") : null;
  btn.disabled = true;
  btn.textContent = tr("处理中…");
  if (res) res.textContent = tr("正在按 cue 写标签并改名，进度看顶部任务条");
  try {
    const r = await api("/api/cue/tag", {
      method: "POST",
      body: JSON.stringify({ cue }),
    });
    if (res) res.textContent = tr("已开始，文件留在原目录，补完去点「预览整理」入库");
    MLD.jobs.watchJob(r.job, false, (j) => {
      // 失败/取消不再说「结束，去入库」：那会引导用户去整理一批没写好标签的文件。
      if (res) res.textContent = j.status === "done"
        ? tr("补标签 + 改名结束：去点「预览整理」按标签入库")
        : MLD.organize.jobFailText(j, tr("补标签 + 改名"));
      scanCue();
    });
  } catch (e) {
    btn.disabled = false;
    btn.textContent = tr("补标签 + 改名");
    if (res) res.textContent = e.message || tr("处理失败");
  }
}

async function splitCue(btn, resume) {
  const cue = btn.getAttribute("data-cuesplit");
  const audio = btn.getAttribute("data-cueaudio");
  const row = btn.parentElement;
  const input = row ? row.querySelector(".cue-out") : null;
  const res = row ? row.querySelector(".org-res") : null;
  const out = input ? input.value.trim() : "";
  btn.disabled = true;
  btn.textContent = resume ? tr("续切中…") : tr("分割中…");
  if (res) res.textContent = resume ? tr("正在续切，已存在的同名分轨会跳过") : tr("正在切分，进度看顶部任务条");
  try {
    const r = await api("/api/cue/split", {
      method: "POST",
      body: JSON.stringify({ cue, audio, out_dir: out, resume: !!resume }),
    });
    if (res) res.textContent = tr("已开始，切完会在待整理目录里出现分轨文件");
    MLD.jobs.watchJob(r.job, false, (j) => {
      // 上次切到一半中断时，输出目录里会留下同名分轨；切分任务会带
      // cue_target_exists 错误码结束，这里给一次「续切」机会。
      if (!resume && j.status === "error" && String(j.message_code || "") === "cue_target_exists") {
        if (res) res.textContent = tr("目录里已有上次切出的分轨");
        btn.disabled = false;
        btn.textContent = tr("分割");
        if (window.confirm(tr("目录里已有上次切出的分轨，是否续切？已存在的同名文件会跳过，只补没切完的。"))) {
          return splitCue(btn, true);
        }
        if (res) res.textContent = tr("已取消：目录里已有同名分轨（可用续切跳过它们）");
        scanCue();
        return;
      }
      if (res) res.textContent = j.status === "done"
        ? tr("切分结束：去点「预览整理」按标签入库")
        : MLD.organize.jobFailText(j, resume ? tr("续切") : tr("切分")) + tr("（残缺分轨可先清掉再重切）");
      scanCue();
    });
  } catch (e) {
    const msg = e && e.message ? e.message : "";
    // 同步预检失败时同样按错误码判断，不依赖中文文案。
    if (!resume && e && e.code === "cue_target_exists") {
      btn.disabled = false;
      btn.textContent = tr("分割");
      if (window.confirm(tr("目录里已有上次切出的分轨，是否续切？已存在的同名文件会跳过，只补没切完的。"))) {
        return splitCue(btn, true);
      }
      if (res) res.textContent = tr("已取消：目录里已有同名分轨（可用续切跳过它们）");
      return;
    }
    btn.disabled = false;
    btn.textContent = tr("分割");
    if (res) res.textContent = msg || tr("分割失败");
  }
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.services。 */
MLD.services = MLD.services || {};
Object.assign(MLD.services, {
  renderSourceHealth, loadSourceHealth, renderCookieSaved, clearCookie,
  renderCookieState, invalidateCookieState, scheduleCookieCheck, checkCookies,
  renderNet, runNetprobe, lookupArtistAliases, scanCue,
  renderCueList, tagCue, splitCue,
});
})(window.MLD = window.MLD || {});
