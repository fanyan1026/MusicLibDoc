/*
 * @export ui: cssAttr, pickImageAsJPEG
 * @import i18n: tr
 */
(function (MLD) {
const { tr } = MLD.i18n;

/* 封面选择：本地图片压缩到 1200px JPEG，附带属性转义。 */
function cssAttr(v) {
  return String(v == null ? "" : v).replace(/\\/g, "\\\\").replace(/"/g, '\\"');
}

/* 选一张本地图片，压到最长边 1200px 的 JPEG，避免 4 MiB 请求上限。 */
function pickImageAsJPEG() {
  return new Promise((resolve, reject) => {
    const inp = document.createElement("input");
    inp.type = "file";
    inp.accept = "image/jpeg,image/png,image/webp";
    inp.addEventListener("change", () => {
      const f = inp.files && inp.files[0];
      if (!f) return resolve(null);
      if (!/^image\//.test(f.type)) return reject(new Error(tr("不是图片文件")));
      if (f.size > 20 * 1024 * 1024) return reject(new Error(tr("图片超过 20MB")));
      const url = URL.createObjectURL(f);
      const img = new Image();
      img.onload = () => {
        try {
          const max = 1200;
          const scale = Math.min(1, max / Math.max(img.naturalWidth || 1, img.naturalHeight || 1));
          const w = Math.max(1, Math.round((img.naturalWidth || 1) * scale));
          const h = Math.max(1, Math.round((img.naturalHeight || 1) * scale));
          const cv = document.createElement("canvas");
          cv.width = w; cv.height = h;
          const ctx = cv.getContext("2d");
          ctx.fillStyle = "#fff";
          ctx.fillRect(0, 0, w, h);
          ctx.drawImage(img, 0, 0, w, h);
          let q = 0.86, out = cv.toDataURL("image/jpeg", q);
          while (out.length > 3_400_000 && q > 0.5) {
            q = Math.max(0.5, q - 0.08);
            out = cv.toDataURL("image/jpeg", q);
          }
          URL.revokeObjectURL(url);
          resolve(out);
        } catch (e) {
          URL.revokeObjectURL(url);
          reject(e);
        }
      };
      img.onerror = () => { URL.revokeObjectURL(url); reject(new Error(tr("图片解码失败"))); };
      img.src = url;
    });
    inp.click();
  });
}

Object.assign(MLD.ui, { cssAttr, pickImageAsJPEG });
})(window.MLD = window.MLD || {});
