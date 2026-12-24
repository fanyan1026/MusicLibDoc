/** 复用取数钩子：轮询任务进度、通用一次性异步。 */
import { useEffect, useState } from "react";
import { get } from "../api/client";
import type { Job } from "../api/types";

export function useJob(jobId: string | null) {
  const [job, setJob] = useState<Job | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    // 切换/清空 jobId 时不能保留上一个任务的快照或错误，否则弹窗会继续显示旧任务。
    setJob(null);
    setError("");
    if (!jobId) return;
    let cancelled = false;
    let timer = 0;
    let failures = 0;
    const tick = async () => {
      try {
        const data = await get<Job>(`/api/job?id=${encodeURIComponent(jobId)}`);
        if (cancelled) return;
        failures = 0;
        setJob(data);
        setError("");
        const st = String(data.status || "");
        if (st !== "running" && st !== "queued") return;
      } catch (e) {
        if (cancelled) return;
        failures += 1;
        setError((e as Error).message);
        const status = Number((e as { status?: number }).status) || 0;
        // 403/404 等永久错误重试也不会好，直接停住；408/429 仍按瞬时故障退避。
        if (status >= 400 && status < 500 && status !== 408 && status !== 429) return;
        // 网络抖动不应让轮询永久停摆：按 1.2s × 1.5^n 退避重试，上限 5s。
      }
      const delay = Math.min(5000, Math.round(1200 * Math.pow(1.5, failures)));
      timer = window.setTimeout(tick, delay);
    };
    void tick();
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [jobId]);
  return { job, error };
}

/** 极简异步加载：视图里大量「拉一次、可重试」的场景，不必各写一套 useState。 */
export function useAsync<T>(fn: () => Promise<T>, deps: unknown[]) {
  const [state, setState] = useState<{ loading: boolean; error: string; data: T | null }>({
    loading: true,
    error: "",
    data: null,
  });
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let cancelled = false;
    setState((s) => ({ ...s, loading: true, error: "" }));
    fn()
      .then((data) => !cancelled && setState({ loading: false, error: "", data }))
      .catch((e) => !cancelled && setState({ loading: false, error: (e as Error).message, data: null }));
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick]);
  return { ...state, reload: () => setTick((n) => n + 1) };
}
