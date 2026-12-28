/** 皮肤与外观：纯前端偏好，改完立即生效，不进服务端配置。 */
import { Field } from "../../components";
import { ACCENT_PRESETS, useUi } from "../../stores/ui";
import { t, trText, type MessageKey } from "../../i18n";

export function SectionSkin() {
  const skinTheme = useUi((s) => s.theme);
  const setSkinTheme = useUi((s) => s.setTheme);
  const accent = useUi((s) => s.accent);
  const opacity = useUi((s) => s.opacity);
  const setAccent = useUi((s) => s.setAccent);
  const setOpacity = useUi((s) => s.setOpacity);
  const resetSkin = useUi((s) => s.resetSkin);

  return (
    <section id="sec-skin" className="card-sec">
      <h3 className="section-title">{t("ui.settings_section_skin.skin_appearance")}</h3>
      <Field label={t("ui.settings_section_skin.skin_mode")} hint={t("ui.settings_section_skin.two_built_in_skins_light")}>
        <div className="chips">
          {(
            [
              ["auto", "ui.settings_section_skin.follow_system"],
              ["light", "ui.app.theme_light"],
              ["dark", "ui.app.theme_dark"],
            ] as ReadonlyArray<readonly ["auto" | "light" | "dark", MessageKey]>
          ).map(([v, label]) => (
            <button
              key={v}
              type="button"
              className={`chip ${skinTheme === v ? "active" : ""}`}
              onClick={() => setSkinTheme(v)}
            >
              {t(label)}
            </button>
          ))}
        </div>
      </Field>
      <Field label={t("ui.settings_section_skin.accent_color")} hint={t("ui.settings_section_skin.affects_buttons_links_selected_states")}>
        <div className="skin-swatches">
          {ACCENT_PRESETS.map((p) => (
            <button
              key={p.key}
              type="button"
              className={`skin-swatch ${accent.toLowerCase() === p.color ? "on" : ""}`}
              onClick={() => setAccent(p.color)}
            >
              <i style={{ background: p.color }} />
              {trText(p.label)}
            </button>
          ))}
          <label className="skin-swatch">
            <input
              type="color"
              value={accent}
              aria-label={t("ui.settings_section_skin.custom_accent_color")}
              onChange={(e) => setAccent(e.target.value)}
              style={{ width: 20, height: 20, padding: 0, border: "none", background: "transparent" }}
            />
            {t("ui.settings_section_skin.custom")}</label>
        </div>
      </Field>
      <Field label={t("ui.settings_section_skin.transparency")} hint={t("ui.settings_section_skin.100_is_flat_and_opaque")}>
        <div className="skin-row">
          <input
            className="skin-slider"
            type="range"
            min={30}
            max={100}
            step={1}
            value={Math.round(opacity * 100)}
            aria-label={t("ui.settings_section_skin.ui_transparency")}
            onChange={(e) => setOpacity(Number(e.target.value) / 100)}
          />
          <span className="skin-opacity-num">{`${Math.round(opacity * 100)}%`}</span>
          <button type="button" className="btn" onClick={resetSkin}>
            {t("ui.settings_section_skin.restore_default")}</button>
        </div>
      </Field>
    </section>
  );
}
