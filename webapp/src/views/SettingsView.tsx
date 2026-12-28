/**
 * 设置面板：所有配置一页收拢，改动按段保存。
 *
 * 每次保存只发改动的那几段（服务端按 patch 合并），避免把 cookies 等
 * 前端不该碰的字段用旧值覆盖回去；保存成功会重新拉一次配置确认真实值。
 *
 * 本文件只管取配置、草稿状态、按段保存和页面骨架；表单模型在
 * settings/model.ts，每一段的具体表单项在 settings/Section*.tsx。
 */
import { useEffect, useMemo, useRef, useState } from "react";
import { get, post } from "../api/client";
import type { Config, OrganizePreset, OrganizeStyleInfo } from "../api/types";
import { t, trText } from "../i18n";
import { useAuth } from "../stores/auth";
import { useLibrary } from "../stores/library";
import { useUi } from "../stores/ui";
import { SECTIONS, buildPatch, dirtyAfterSave, mergeDirtyDraft, toDraft, type Draft, type SectionId } from "./settings/model";
import { SectionAccount } from "./settings/SectionAccount";
import { SectionAlias } from "./settings/SectionAlias";
import { SectionAutomation } from "./settings/SectionAutomation";
import { SectionLibrary } from "./settings/SectionLibrary";
import { SectionLyric } from "./settings/SectionLyric";
import { SectionMaint } from "./settings/SectionMaint";
import { SectionNet } from "./settings/SectionNet";
import { SectionOrganize } from "./settings/SectionOrganize";
import { SectionScan } from "./settings/SectionScan";
import { SectionSkin } from "./settings/SectionSkin";

// 设置页全是管理员配置，只读访客不需要看到任何输入框或只读提示；
// 入口和路由已隐藏，这里再兜底避免直接渲染组件时闪现配置表单。
export default function SettingsView() {
  const viewer = useAuth((s) => s.viewer);
  const authLoaded = useAuth((s) => s.loaded);
  if (authLoaded && viewer) return null;
  return <SettingsViewAdmin />;
}

function SettingsViewAdmin() {
  // 首次 /api/health 返回前 role 未探明，先渲染载入态，避免管理按钮在访客首屏闪现。
  const viewer = useAuth((s) => s.viewer);
  const authLoaded = useAuth((s) => s.loaded);
  const cfg = useLibrary((s) => s.config);
  const cfgLoading = useLibrary((s) => s.configLoading);
  const cfgError = useLibrary((s) => s.configError);
  const [version, setVersion] = useState("");
  const [draft, setDraft] = useState<Draft | null>(cfg ? toDraft(cfg) : null);
  const [dirty, setDirty] = useState<Set<SectionId>>(new Set());
  const [saving, setSaving] = useState(false);
  const [styleInfo, setStyleInfo] = useState<OrganizeStyleInfo | null>(null);
  // 保存是异步的、表单又没锁：闭包里的 draft/dirty 只是「点保存那一刻」的快照。
  // 草稿和脏标记的读写统一过 ref，回读服务器值时才拿得到用户期间新敲的内容。
  const draftRef = useRef<Draft | null>(draft);
  const dirtyRef = useRef<Set<SectionId>>(dirty);
  const savingRef = useRef(false);

  const applyDraft = (next: Draft | null) => {
    draftRef.current = next;
    setDraft(next);
  };
  const applyDirty = (next: Set<SectionId>) => {
    dirtyRef.current = next;
    setDirty(next);
  };

  useEffect(() => {
    if (cfg && !draftRef.current) applyDraft(toDraft(cfg));
  }, [cfg]);

  // 版本号只从 /api/health 取：状态轮询不含版本，别为一行字去改轮询结构。
  useEffect(() => {
    void get<Record<string, unknown>>("/api/health")
      .then((h) => setVersion(String(h.version || "")))
      .catch(() => undefined);
  }, []);

  // 内置命名风格与「当前库形状」：选择风格只填模板，整理执行仍以模板为准。
  useEffect(() => {
    void get<OrganizeStyleInfo>("/api/organize/style")
      .then(setStyleInfo)
      .catch(() => undefined);
  }, []);

  const set = <K extends keyof Draft>(key: K, value: Draft[K], section: SectionId) => {
    const cur = draftRef.current;
    if (cur) applyDraft({ ...cur, [key]: value });
    applyDirty(new Set(dirtyRef.current).add(section));
  };

  const save = async (section?: SectionId) => {
    const sent = draftRef.current;
    if (!sent || savingRef.current) return;
    savingRef.current = true;
    setSaving(true);
    try {
      const res = await post<{ warnings?: unknown[] }>("/api/config", buildPatch(sent, section));
      useUi.getState().toastOk("已保存");
      const warns = (res?.warnings || []).map((w) => trText(String(w || "").trim())).filter(Boolean);
      if (warns.length) useUi.getState().toastWarn(warns.join("；"));
      // 只清「内容跟发出去的一致」的段：请求往返期间用户还能继续输入，
      // 那部分改动服务端没有，必须继续算脏，否则下面回读的值会把它覆盖掉。
      const remaining = dirtyAfterSave(sent, draftRef.current || sent, dirtyRef.current, section);
      applyDirty(remaining);
      try {
        const fresh = await get<Config>("/api/config");
        useLibrary.setState({ config: fresh });
        const cur = draftRef.current;
        applyDraft(remaining.size && cur ? mergeDirtyDraft(toDraft(fresh), cur, remaining) : null);
      } catch {
        // 读回失败不能把草稿清空：cfg 引用没变，上面的 useEffect([cfg]) 不会重新
        // 初始化，页面会永久停在「正在读取配置…」。保留草稿并明确告知「保存成功
        // 但没核对上服务器值」，让用户自己刷新核对。
        useUi.getState().toastWarn(t("ui.settings.saved_but_re_reading_configuration"));
      }
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      savingRef.current = false;
      setSaving(false);
    }
  };

  const providerKeys = useMemo(() => Object.keys(draft?.providers || {}), [draft]);
  const presets = styleInfo?.presets || [];
  const matchedPreset = presets.find((p) => p.key === draft?.style || p.name === draft?.style);
  const detected = styleInfo?.detected;
  const applyPreset = (p?: OrganizePreset) => {
    const cur = draftRef.current;
    if (cur) applyDraft({ ...cur, style: p?.key || "", template: p?.template || cur.template });
    applyDirty(new Set(dirtyRef.current).add("sec-org"));
  };
  const applyTemplate = (template: string) => {
    const cur = draftRef.current;
    if (cur) applyDraft({ ...cur, style: "", template: template || cur.template });
    applyDirty(new Set(dirtyRef.current).add("sec-org"));
  };

  if (!authLoaded || !draft) {
    return (
      <section className="pane">
        <header className="pane-head">
          <div>
            <h2>{t("ui.common.settings")}</h2>
            {cfgError && !draft ? (
              <p className="error">{t("ui.common.read_failed_2", { error: cfgError })}</p>
            ) : (
              <p className="muted">{t("ui.settings.loading_configuration")}</p>
            )}
          </div>
          {cfgError && !draft ? (
            <div className="pane-actions">
              <button
                className="btn primary"
                disabled={cfgLoading}
                onClick={() => void useLibrary.getState().loadConfig()}
              >
                {t("ui.common.retry")}
              </button>
            </div>
          ) : null}
        </header>
      </section>
    );
  }

  const shared = { draft, set, save, saving, viewer };

  return (
    <section className="pane">
      <header className="pane-head">
        <div>
          <h2>{t("ui.common.settings")}</h2>
          <p className="muted">{t("ui.settings.click_save_after_editing_each")}</p>
        </div>
        {!viewer ? (
          <div className="pane-actions">
            <button
              className="btn ghost"
              onClick={() => {
                if (cfg) {
                  // 必须走 applyDraft/applyDirty：直接 setState 会让 draftRef/dirtyRef
                  // 留在旧值，下一次输入或保存会拿过期草稿覆盖刚放弃的改动。
                  applyDraft(toDraft(cfg));
                  applyDirty(new Set());
                }
              }}
            >
              {t("ui.settings.discard_changes")}</button>
            <button className="btn primary" disabled={saving} onClick={() => void save()}>
              {t("ui.common.save_all")}</button>
          </div>
        ) : null}
      </header>

      <nav className="subnav">
        {SECTIONS.map((s) => (
          <button
            key={s.id}
            className="chip"
            onClick={() => document.getElementById(s.id)?.scrollIntoView({ behavior: "smooth", block: "start" })}
          >
            {t(s.label)}
          </button>
        ))}
      </nav>

      <div className="settings">
        <SectionSkin />
        <SectionLibrary {...shared} />
        <SectionScan {...shared} />
        <SectionOrganize {...shared} presets={presets} matchedPreset={matchedPreset} detected={detected} applyPreset={applyPreset} applyTemplate={applyTemplate} />
        <SectionLyric {...shared} providerKeys={providerKeys} />
        <SectionAlias {...shared} />
        <SectionNet {...shared} />
        <SectionAccount {...shared} cfg={cfg} />
        <SectionAutomation {...shared} />
        <SectionMaint version={version} />
      </div>
    </section>
  );
}
