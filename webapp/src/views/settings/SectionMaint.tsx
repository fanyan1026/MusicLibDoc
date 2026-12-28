/** 维护与关于：缓存/封面/日志、更新检查与配置恢复，都是点一下立即执行。 */
import { t } from "../../i18n";
import { CachePanel, CoverDiagPanel, LogsPanel, RestorePanel, UpdatePanel } from "./Panels";

export function SectionMaint({ version }: { version: string }) {
  return (
    <section id="sec-maint" className="card-sec">
      <h3 className="section-title">{t("ui.settings_section_maint.cache_logs")}</h3>
      <CachePanel />
      <CoverDiagPanel />
      <LogsPanel />
      <h4 className="sub-title">{t("ui.settings_section_maint.updates_recovery")}</h4>
      <UpdatePanel version={version} />
      <RestorePanel />
    </section>
  );
}
