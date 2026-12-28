// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Track } from "../../api/types";
import { Toasts } from "../../components/feedback";
import { t } from "../../i18n";
import { useUi } from "../../stores/ui";
import { CandidatePicker } from "./CandidatePicker";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

beforeEach(() => {
  localStorage.clear();
  useUi.setState({ toasts: [] });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.setState({ toasts: [] });
});

describe("CandidatePicker 交互", () => {
  it("选中候选保存失败时展示后端错误文案，并发送完整保存载荷", async () => {
    const track = { id: "t1", name: "夜曲.flac", title: "夜曲", artist: "周杰伦" } as Track;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.startsWith("/api/sources")) {
        return jsonResponse(200, { list: [{ name: "netease", label: "网易云", enabled: true }] });
      }
      if (url.startsWith("/api/candidates?") && (init?.method || "GET") === "POST") {
        return jsonResponse(200, { id: "job-cand" });
      }
      if (url.startsWith("/api/job?id=job-cand")) {
        return jsonResponse(200, {
          id: "job-cand",
          status: "done",
          summary: {
            candidates: [
              {
                source: "netease",
                id: "c1",
                title: "夜曲",
                artist: "周杰伦",
                album: "十一月的萧邦",
                text: "[00:01.00]一群嗜血的蚂蚁",
                duration: 227,
              },
            ],
          },
        });
      }
      if (url === "/api/candidates/save") {
        return jsonResponse(400, {
          error: "候选歌词保存失败：目标文件不可写",
          code: "candidate_save_failed",
        });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<><CandidatePicker track={track} onClose={() => undefined} onSaved={() => undefined} /><Toasts /></>);

    fireEvent.click(await screen.findByRole("button", { name: t("ui.common.search") }));
    fireEvent.click(await screen.findByRole("button", { name: t("ui.common.use_this") }));

    await waitFor(() => {
      expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text.includes("目标文件不可写"))).toBe(true);
    });
    expect(await screen.findByText(/目标文件不可写/)).toBeTruthy();

    const saveCall = fetchMock.mock.calls.find(([u]) => String(u) === "/api/candidates/save");
    expect(saveCall).toBeTruthy();
    expect(JSON.parse(String(saveCall?.[1]?.body))).toEqual({
      track_id: "t1",
      choice: { source: "netease", id: "c1", text: "[00:01.00]一群嗜血的蚂蚁" },
      dry_run: false,
    });
  });
});