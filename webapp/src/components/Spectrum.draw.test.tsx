// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useUi } from "../stores/ui";
import { SpectrumModal } from "./spectrum";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function deferred<T>() {
  let resolve: (v: T) => void = () => undefined;
  let reject: (e: Error) => void = () => undefined;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

/** 4x2 灰度字节（转成 base64），覆盖 wfColor 中低/中/高段与 0/255 边界。 */
const WATERFALL_DATA = btoa(String.fromCharCode(0, 32, 96, 160, 200, 230, 248, 255));

function makeCtx() {
  const texts: string[] = [];
  const ctx = {
    fillStyle: "",
    strokeStyle: "",
    lineWidth: 1,
    font: "",
    imageSmoothingEnabled: false,
    clearRect: vi.fn(),
    fillRect: vi.fn(),
    beginPath: vi.fn(),
    moveTo: vi.fn(),
    lineTo: vi.fn(),
    stroke: vi.fn(),
    fillText: vi.fn((text: string) => {
      texts.push(String(text));
    }),
    setLineDash: vi.fn(),
    drawImage: vi.fn(),
    measureText: vi.fn((text: string) => ({ width: String(text).length * 6 })),
    createImageData: vi.fn((w: number, h: number) => ({ data: new Uint8ClampedArray(w * h * 4) })),
    putImageData: vi.fn(),
    texts,
  };
  return ctx;
}

function mockCanvas(ctx: ReturnType<typeof makeCtx> | null) {
  return vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(() => ctx as unknown as CanvasRenderingContext2D);
}

const fullData = {
  level: "ok",
  rate: 44100,
  cutoff_hz: 20000,
  seconds: 125,
  nyquist_hz: 22050,
  width: 4,
  height: 2,
  data: WATERFALL_DATA,
  freqs: [100, 5000, 10000, 15000],
  db: [-10, -40, -80, -130],
  reasons: ["hf_cliff", "step_22k", "custom_reason"],
};

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("SpectrumModal 频段绘制与页签", () => {
  it("加载全曲谱面、时频谱/曲线切换、单帧按需加载并缓存、原因文案与时长信息", async () => {
    const ctx = makeCtx();
    const getCtx = mockCanvas(ctx);
    const frameDeferred = deferred<Response>();
    let frameCalls = 0;
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/api/track/fullspectrum?track=t1")) return jsonResponse(200, fullData);
      if (url.includes("/api/track/spectrum?track=t1")) {
        frameCalls += 1;
        return frameDeferred.promise;
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<SpectrumModal trackId="t1" title="曲目一" onClose={() => undefined} />);
    expect(screen.getByText("正在计算全曲谱面…（整首逐帧分析，约 1–5 秒）")).toBeTruthy();
    expect(await screen.findByText("时频谱")).toBeTruthy();
    expect(screen.getByText("结论：无损 · 采样率 44.1k · 高频截止 20000 Hz · 全曲 125 秒")).toBeTruthy();
    expect(screen.getByText("依据：高频陡降、疑为升频（内容止于 22.05k）、custom_reason")).toBeTruthy();
    expect(screen.getByText("曲目一")).toBeTruthy();
    expect(document.querySelector("canvas.spectrum")).toBeTruthy();

    // 默认时频谱：绘制了瀑布底图、参考线与时间轴；125 秒使用 m:ss 标签。
    expect(ctx.drawImage).toHaveBeenCalled();
    expect(ctx.putImageData).toHaveBeenCalled();
    expect(ctx.texts).toContain("128k 截止");
    expect(ctx.texts).toContain("有损上限 21.5k");
    expect(ctx.texts).toContain("截止 20.0k");
    expect(ctx.texts).toContain("0:00");
    expect(ctx.texts).toContain("2:05");

    // 切曲线：不显示「全曲」后缀，仍保留结论和依据。
    fireEvent.click(screen.getByRole("button", { name: "曲线" }));
    expect(screen.getByText("结论：无损 · 采样率 44.1k · 高频截止 20000 Hz")).toBeTruthy();
    expect(ctx.texts).toContain("0 dB");
    expect(ctx.texts).toContain("截止 20.0k");
    expect(ctx.texts.some((t) => t.includes("奈奎斯特 22."))).toBe(true);

    // 切单帧：先显示忙碌，再展示单帧结论 / 依据 / 取样时间。
    fireEvent.click(screen.getByRole("button", { name: "单帧" }));
    expect(await screen.findByText("正在算单帧谱…")).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/track/spectrum?track=t1",
      expect.objectContaining({ headers: { "Content-Type": "application/json" } }),
    );
    frameDeferred.resolve(
      jsonResponse(200, {
        stored_level: "fake",
        start_s: 12.6,
        nyquist_hz: 24000,
        cutoff_hz: 21000,
        freqs: [500, 4000],
        db: [-20, -100],
        reasons: ["bit_depth_padded", "unknown_code"],
      }),
    );
    expect(await screen.findByText(/单帧结论：假无损/)).toBeTruthy();
    expect(screen.getByText(/取样于 13 秒/)).toBeTruthy();
    expect(screen.getByText("依据：位深补齐、unknown_code")).toBeTruthy();
    expect(screen.queryByText("正在算单帧谱…")).toBeNull();
    expect(frameCalls).toBe(1);

    // 已缓存的单帧再次打开不重复请求。
    fireEvent.click(screen.getByRole("button", { name: "曲线" }));
    fireEvent.click(screen.getByRole("button", { name: "单帧" }));
    expect(screen.getByText(/单帧结论：假无损/)).toBeTruthy();
    expect(frameCalls).toBe(1);

    // 回到时频谱，恢复全曲依据。
    fireEvent.click(screen.getByRole("button", { name: "时频谱" }));
    expect(screen.getByText("依据：高频陡降、疑为升频（内容止于 22.05k）、custom_reason")).toBeTruthy();
    expect(screen.getByText(/全曲 125 秒/)).toBeTruthy();
    expect(getCtx).toHaveBeenCalled();
  });

  it("无判定级别、低采样率、缺频点与短时长 1 秒窗的绘制分支", async () => {
    const ctx = makeCtx();
    mockCanvas(ctx);
    const data = {
      nyquist_hz: 10000,
      seconds: 12,
      width: 0,
      height: 2,
      data: WATERFALL_DATA,
      freqs: [100, 200],
      db: [],
      cutoff_hz: 0,
    };
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/api/track/fullspectrum")) return jsonResponse(200, data);
      if (url.includes("/api/track/spectrum")) return jsonResponse(200, { start_s: 0 });
      return jsonResponse(404, {});
    }));
    const { rerender } = render(<SpectrumModal trackId="t-low" title="低采样" onClose={() => undefined} />);
    expect(await screen.findByText(/只读分析，不改动文件。/)).toBeTruthy();
    // 低奈奎斯特下跳过两条参考线；时长小于 60 秒显示秒数小数与 0:ss。
    expect(ctx.texts).not.toContain("128k 截止");
    expect(ctx.texts).toContain("0.0s");
    expect(ctx.texts).toContain("0:12");

    // 曲线：db 为空时不画曲线，只画坐标与参考线；奈奎斯特文本在曲线图里。
    fireEvent.click(screen.getByRole("button", { name: "曲线" }));
    expect(ctx.texts).toContain("0 dB");
    expect(ctx.texts).toContain("-120 dB");
    expect(ctx.texts.some((t) => t.includes("奈奎斯特 10.0k"))).toBe(true);

    // 单帧返回无 level/stored_level/start_s：结论用破折号，不显示取样时间。
    fireEvent.click(screen.getByRole("button", { name: "单帧" }));
    expect(await screen.findByText("单帧结论：—")).toBeTruthy();
    expect(screen.queryByText(/取样于/)).toBeNull();

    // 同 trackId 内数据不到 2 位小数/非数字时使用兜底：切换曲目复用一套渲染仍不抛错。
    rerender(<SpectrumModal trackId="t-low" title="低采样" onClose={() => undefined} />);
    fireEvent.click(screen.getByRole("button", { name: "时频谱" }));
    expect(screen.getByText(/只读分析，不改动文件。/)).toBeTruthy();
  });

  it("canvas 2d 上下文不可用与瀑布图数据尺寸不足时安全跳过绘制", async () => {
    mockCanvas(null);
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/api/track/fullspectrum")) {
        return jsonResponse(200, { level: "unknown", nyquist_hz: 22050, width: 2, height: 5, data: btoa("ab") });
      }
      if (url.includes("/api/track/spectrum")) return jsonResponse(200, { level: "ok", nyquist_hz: 22050 });
      return jsonResponse(404, {});
    }));
    render(<SpectrumModal trackId="t-null" title="无上下文" onClose={() => undefined} />);
    expect(await screen.findByText("结论：未判定")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "曲线" }));
    fireEvent.click(screen.getByRole("button", { name: "单帧" }));
    expect(await screen.findByText(/单帧结论：无损/)).toBeTruthy();
    expect(document.querySelector("canvas.spectrum")).toBeTruthy();
  });

  it("全曲谱面失败时展示错误并隐藏加载态，无时长/采样率时省略对应文案", async () => {
    mockCanvas(makeCtx());
    let failFull = true;
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/api/track/fullspectrum")) {
        if (failFull) return jsonResponse(500, { error: "全曲分析失败" });
        return jsonResponse(200, { stored_level: "weird", reasons: [] });
      }
      return jsonResponse(404, {});
    }));
    render(<SpectrumModal trackId="t-err" title="失败" onClose={() => undefined} />);
    expect(await screen.findByText("频谱加载失败：全曲分析失败")).toBeTruthy();
    expect(screen.queryByText("正在计算全曲谱面…（整首逐帧分析，约 1–5 秒）")).toBeNull();
    expect(document.querySelector("canvas.spectrum")).toBeNull();

    cleanup();
    failFull = false;
    render(<SpectrumModal trackId="t-err2" title="未知级别" onClose={() => undefined} />);
    expect(await screen.findByText("结论：weird")).toBeTruthy();
    expect(screen.queryByText(/采样率/)).toBeNull();
    expect(screen.queryByText(/高频截止/)).toBeNull();
    expect(screen.queryByText(/依据：/)).toBeNull();
  });

  it("单帧请求失败展示错误并释放忙碌态", async () => {
    mockCanvas(makeCtx());
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/api/track/fullspectrum")) return jsonResponse(200, fullData);
      if (url.includes("/api/track/spectrum")) return jsonResponse(500, { error: "单帧超时" });
      return jsonResponse(404, {});
    }));
    render(<SpectrumModal trackId="t-frame-err" title="单帧失败" onClose={() => undefined} />);
    await screen.findByText("时频谱");
    fireEvent.click(screen.getByRole("button", { name: "单帧" }));
    expect(await screen.findByText("频谱加载失败：单帧超时")).toBeTruthy();
    expect(screen.queryByText("正在算单帧谱…")).toBeNull();
    // 全曲数据仍在，页签仍可切回。
    fireEvent.click(screen.getByRole("button", { name: "曲线" }));
    expect(screen.getByText(/结论：无损/)).toBeTruthy();
  });

  it("切换曲目会中止旧全曲请求并忽略迟到响应，新曲目正常加载", async () => {
    const ctx = makeCtx();
    mockCanvas(ctx);
    const oldFull = deferred<Response>();
    let oldSignal: AbortSignal | undefined;
    const newData = { level: "suspect", rate: 48000, seconds: 30, nyquist_hz: 24000 };
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes("/api/track/fullspectrum?track=old")) {
        oldSignal = init?.signal || undefined;
        return oldFull.promise;
      }
      if (url.includes("/api/track/fullspectrum?track=new")) return jsonResponse(200, newData);
      if (url.includes("/api/track/spectrum?track=new")) return jsonResponse(200, { level: "ok" });
      return jsonResponse(404, {});
    }));
    const { rerender } = render(<SpectrumModal trackId="old" title="旧曲目" onClose={() => undefined} />);
    expect(await screen.findByText("正在计算全曲谱面…（整首逐帧分析，约 1–5 秒）")).toBeTruthy();

    rerender(<SpectrumModal trackId="new" title="新曲目" onClose={() => undefined} />);
    expect(oldSignal?.aborted).toBe(true);
    expect(await screen.findByText(/结论：可疑/)).toBeTruthy();
    expect(screen.getByText(/全曲 30 秒/)).toBeTruthy();

    // 旧请求迟到：不得覆盖新曲目状态。
    await act(async () => {
      oldFull.resolve(jsonResponse(200, fullData));
      await Promise.resolve();
    });
    expect(screen.getByText(/结论：可疑/)).toBeTruthy();
    expect(screen.queryByText(/结论：无损/)).toBeNull();

    // 新曲目单帧按新 trackId 发起请求。
    fireEvent.click(screen.getByRole("button", { name: "单帧" }));
    expect(await screen.findByText(/单帧结论：无损/)).toBeTruthy();
  });
});