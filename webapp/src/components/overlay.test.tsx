// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useUi } from "../stores/ui";
import { MoreMenu } from "./overlay";

beforeEach(() => {
  useUi.getState().setLang("zh-CN");
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  useUi.getState().setLang("zh-CN");
});

describe("MoreMenu", () => {
  it("动作文案重复时仍使用唯一 key，不产生 React 重复 key 警告", () => {
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    const first = vi.fn();
    const second = vi.fn();
    render(
      <MoreMenu
        items={[
          { label: "打开", onSelect: first },
          { label: "打开", onSelect: second },
        ]}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "更多" }));
    const entries = screen.getAllByRole("menuitem");
    fireEvent.click(entries[1]);
    expect(second).toHaveBeenCalledTimes(1);
    expect(first).not.toHaveBeenCalled();
    expect(errors.mock.calls.some((c) => String(c[0]).includes("same key"))).toBe(false);
  });
});