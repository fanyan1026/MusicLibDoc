import { describe, expect, it } from "vitest";
import { partialTagMessage } from "./common";

describe("partialTagMessage", () => {
  it("展示实际已写入数量与失败明细", () => {
    const msg = partialTagMessage(3, ["第 1 首：写盘失败", "第 2 首：权限不足"]);
    expect(msg).toContain("已写入 3 首");
    expect(msg).toContain("曲库索引未同步");
    expect(msg).toContain("第 1 首：写盘失败");
    expect(msg).toContain("第 2 首：权限不足");
  });

  it("没有写入成功时不虚报已写入数量", () => {
    const msg = partialTagMessage(0, []);
    expect(msg).not.toContain("已写入");
    expect(msg).toContain("写入排队超时");
  });
});