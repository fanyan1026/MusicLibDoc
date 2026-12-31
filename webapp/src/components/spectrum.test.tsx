// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SpectrumModal } from "./spectrum";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("SpectrumModal", () => {
  it("后端返回非法 base64 时不抛异常", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      ok: true, width: 2, height: 2, data: "!!!not-base64!!!",
      nyquist_hz: 22050, seconds: 10, level: "ok", reasons: [],
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("fetch", fetchMock);
    const getContext = vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(() => ({
      clearRect() {}, fillRect() {}, beginPath() {}, moveTo() {}, lineTo() {}, stroke() {},
      fillText() {}, setLineDash() {}, drawImage() {}, measureText: () => ({ width: 0 }),
    }) as unknown as CanvasRenderingContext2D);

    render(<SpectrumModal trackId="t1" title="曲目" onClose={() => undefined} />);
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(document.querySelector("canvas")).toBeTruthy());
    expect(getContext).toHaveBeenCalled();
  });

  it("切换曲目会清空上一首谱面，新曲目失败时不残留旧图", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("track=t1")) {
        return new Response(JSON.stringify({
          ok: true, width: 2, height: 2, data: "AAAA", nyquist_hz: 22050,
          seconds: 10, level: "ok", reasons: [],
        }), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({ code: "spectrum_failed", message: "新曲目失败" }), {
        status: 500, headers: { "Content-Type": "application/json" },
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(() => ({
      clearRect() {}, fillRect() {}, beginPath() {}, moveTo() {}, lineTo() {}, stroke() {},
      fillText() {}, setLineDash() {}, drawImage() {}, measureText: () => ({ width: 0 }),
    }) as unknown as CanvasRenderingContext2D);

    const { rerender } = render(<SpectrumModal trackId="t1" title="曲目" onClose={() => undefined} />);
    await waitFor(() => expect(document.querySelector("canvas")).toBeTruthy());
    rerender(<SpectrumModal trackId="t2" title="曲目" onClose={() => undefined} />);
    await waitFor(() => expect(screen.getByText(/频谱加载失败：/)).toBeTruthy());
    expect(document.querySelector("canvas")).toBeNull();
  });
});
