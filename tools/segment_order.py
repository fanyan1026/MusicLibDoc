"""分段加载顺序：由 deps.json 的依赖边拓扑排序得出，而不是靠文件名/历史顺序。

为什么需要这张表：拼接产物里 `import { x } from "./p.esm.js"` 会变成 IIFE 顶部的
`const { x } = MLD.<ns>`，那是**加载期**解构，provider 必须已经跑过。历史顺序是拆分
原始巨文件时的物理顺序，跟依赖方向并不一致（UI 段在前、动作段在后，是旧代码的写法）。

规则：
  - provider 一定排在使用方之前（Kahn + 同层按 baseline 索引小的先出，尽量少动）；
  - `00-state` / `00-state2-schema` 固定最先（数据体与字段登记，别段加载期就要读）；
  - `00-i18n` 固定最先（普通脚本，独立文件，永远在 app.js 之前加载）；
  - `99-boot` 固定最后（唯一启动入口）；
  - 出现环直接报错并打印组分，不猜。
"""
from __future__ import annotations

import heapq


PIN_HEAD = ("00-i18n.js", "00-state.esm.js", "00-state2-schema.esm.js")
PIN_TAIL = ("99-boot.esm.js",)


def strongly_connected(names, edges):
    """Tarjan：返回大小 >= 2 的强连通分量（用来把「算不出顺序」讲清楚）。"""
    adj = {n: [] for n in names}
    for consumer, provider in edges:
        if consumer in adj and provider in adj:
            adj[provider].append(consumer)
    index, low, stack, on, out = {}, {}, [], set(), []
    counter = [0]

    def walk(v):
        index[v] = low[v] = counter[0]
        counter[0] += 1
        stack.append(v)
        on.add(v)
        for w in adj[v]:
            if w not in index:
                walk(w)
                low[v] = min(low[v], low[w])
            elif w in on:
                low[v] = min(low[v], index[w])
        if low[v] == index[v]:
            comp = []
            while True:
                w = stack.pop()
                on.discard(w)
                comp.append(w)
                if w == v:
                    break
            if len(comp) > 1:
                out.append(sorted(comp))

    for n in names:
        if n not in index:
            walk(n)
    return out


def load_order(names, deps):
    """names 是 baseline 顺序（CUTS），deps 是 {使用方: {定义方: [成员]}}。"""
    base = {n: i for i, n in enumerate(names)}
    edges = {(a, b) for a, providers in deps.items() for b in providers if a in base and b in base}
    cycles = strongly_connected(names, edges)
    if cycles:
        raise ValueError("分段依赖出现环，无法定加载顺序：" + " / ".join(", ".join(c) for c in cycles))

    head = [n for n in names if n in PIN_HEAD]
    tail = [n for n in names if n in PIN_TAIL]
    inner = [n for n in names if n not in head and n not in tail]

    # 边 a->b 表示「a 用 b」：b 先跑，a 等 b。
    waits: dict[str, set[str]] = {n: set() for n in inner}     # 消费者等谁
    unlock: dict[str, set[str]] = {n: set() for n in names}    # 谁等它
    for consumer, provider in edges:
        if consumer in waits and provider in base and provider not in waits[consumer]:
            waits[consumer].add(provider)
            unlock[provider].add(consumer)

    out = list(head)
    emitted = set(head)
    for n in head:
        for consumer in unlock[n]:
            waits[consumer].discard(n)

    ready = [(base[n], n) for n in inner if not waits[n]]
    heapq.heapify(ready)
    while ready:
        _i, n = heapq.heappop(ready)
        if n in emitted:
            continue
        out.append(n)
        emitted.add(n)
        for consumer in unlock.get(n, ()):
            waits[consumer].discard(n)
            if not waits[consumer] and consumer not in emitted:
                heapq.heappush(ready, (base[consumer], consumer))
    stuck = [n for n in inner if n not in emitted]
    if stuck:
        raise ValueError("拓扑排序算不完（依赖成环或指向不存在的段）：" + "、".join(stuck))
    return out + tail
