/** 皮肤与外观：纯前端偏好，改完立即生效，不进服务端配置。 */
import { Field } from "../../components";
import { ACCENT_PRESETS, useUi } from "../../stores/ui";
import { t as __t } from "../../i18n";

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
      <h3 className="section-title">{__t("皮肤与外观")}</h3>
      <Field label={__t("皮肤模式")} hint={__t("内置浅色、深色 2 套默认皮肤；跟随系统会随设备深浅色自动切换。")}>
        <div className="chips">
          {(
            [
              ["auto", "跟随系统"],
              ["light", "浅色"],
              ["dark", "深色"],
            ] as const
          ).map(([v, label]) => (
            <button
              key={v}
              type="button"
              className={`chip ${skinTheme === v ? "active" : ""}`}
              onClick={() => setSkinTheme(v)}
            >
              {__t(label)}
            </button>
          ))}
        </div>
      </Field>
      <Field label={__t("主题色")} hint={__t("影响按钮、链接、选中态与毛玻璃背景光斑；也可用取色器自定义任意颜色。")}>
        <div className="skin-swatches">
          {ACCENT_PRESETS.map((p) => (
            <button
              key={p.key}
              type="button"
              className={`skin-swatch ${accent.toLowerCase() === p.color ? "on" : ""}`}
              onClick={() => setAccent(p.color)}
            >
              <i style={{ background: p.color }} />
              {__t(p.label)}
            </button>
          ))}
          <label className="skin-swatch">
            <input
              type="color"
              value={accent}
              aria-label={__t("自定义主题色")}
              onChange={(e) => setAccent(e.target.value)}
              style={{ width: 20, height: 20, padding: 0, border: "none", background: "transparent" }}
            />
            {__t("自定义")}</label>
        </div>
      </Field>
      <Field label={__t("透明度")} hint={__t("100% 为标准扁平不透明；调低后侧栏与卡片变为半透明毛玻璃（Apple 风格）。")}>
        <div className="skin-row">
          <input
            className="skin-slider"
            type="range"
            min={30}
            max={100}
            step={1}
            value={Math.round(opacity * 100)}
            aria-label={__t("界面透明度")}
            onChange={(e) => setOpacity(Number(e.target.value) / 100)}
          />
          <span className="skin-opacity-num">{__t(Math.round(opacity * 100))}%</span>
          <button type="button" className="btn" onClick={resetSkin}>
            {__t("恢复默认")}</button>
        </div>
      </Field>
    </section>
  );
}
