// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import App from "./App";
import { useAuth } from "./stores/auth";
import { useLibrary } from "./stores/library";
import { useUi } from "./stores/ui";

const album = {
  id: "al-1",
  name: "Teeth",
  artist: "5 Seconds Of Summer",
  artist_id: "ar-1",
  state: "none",
  stats: { tracks: 1, ok: 1, missing: 0, bad: 0, warn: 0, info: 0 },
};

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
  useLibrary.setState({
    albums: [album],
    artists: [],
    stats: {},
    loading: false,
    loaded: true,
    error: null,
  });
});

afterEach(() => {
  cleanup();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
  useLibrary.setState({ albums: [], artists: [], stats: {}, loading: false, error: null });
});

describe("界面语言切换", () => {
  it("在乐库专辑页切换英文立即生效，且保留页面内筛选输入", async () => {
    render(
      <MemoryRouter initialEntries={["/albums"]}>
        <App />
      </MemoryRouter>,
    );

    expect(await screen.findByRole("heading", { name: "乐库专辑" })).toBeTruthy();
    const search = screen.getByPlaceholderText("搜索专辑 / 歌手") as HTMLInputElement;
    fireEvent.change(search, { target: { value: "Teeth" } });

    fireEvent.change(screen.getByTitle("切换界面语言"), { target: { value: "en" } });

    expect(screen.getByRole("heading", { name: "Albums" })).toBeTruthy();
    expect(screen.getByPlaceholderText("Search album / artist")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "Download lyrics" })).toHaveLength(2);
    expect(screen.getByRole("button", { name: "View album" })).toBeTruthy();
    expect((screen.getByPlaceholderText("Search album / artist") as HTMLInputElement).value).toBe("Teeth");

    // 手机底栏的英文标签用短名，避免六个入口互相压字；侧栏仍保留完整名称。
    const tabbar = document.querySelector(".tabbar") as HTMLElement;
    expect(within(tabbar).getByRole("link", { name: "Library" })).toBeTruthy();
    expect(within(tabbar).getByRole("link", { name: "Pending" })).toBeTruthy();
    expect(within(tabbar).queryByText("Music library directories")).toBeNull();
    expect(screen.getByRole("link", { name: "Music library directories" })).toBeTruthy();

    // 路由变化后缓存必须更新，不能因为复用上一份 outlet 停在旧页面。
    const rail = document.querySelector(".rail") as HTMLElement;
    fireEvent.click(within(rail).getByRole("link", { name: "Jobs" }));
    expect(await screen.findByRole("heading", { name: "Jobs" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Albums" })).toBeNull();
  });
});