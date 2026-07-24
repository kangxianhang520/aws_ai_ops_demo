import { useEffect, useMemo, useState } from "react";
import { getAnalytics, getLeaderboard, type AnalyticsSummary, type LeaderboardItem } from "../lib/api";
import { telemetry } from "../lib/telemetry";

const EVENT_LABELS: Record<string, string> = {
  game_started: "游戏启动", game_over: "游戏结束", score_submitted: "成绩提交",
  frontend_error: "JS 异常", unhandled_rejection: "Promise 异常", resource_error: "资源失败",
  api_error: "API 异常", api_performance: "API 性能", navigation_performance: "页面性能",
  web_vital: "Web Vitals", long_task_summary: "长任务", canary_heartbeat: "云端巡检",
};

export function DashboardPage() {
  const [items, setItems] = useState<LeaderboardItem[]>([]);
  const [analytics, setAnalytics] = useState<AnalyticsSummary | null>(null);
  const [hours, setHours] = useState(24);
  const [message, setMessage] = useState("");
  const [loading, setLoading] = useState(false);
  const [stats, setStats] = useState(() => telemetry.stats());
  const sdkLabel = stats.status === "healthy" ? "正常" : stats.status === "error" ? "异常" : stats.status === "unconfigured" ? "未配置" : "等待上报";
  const maxEventCount = Math.max(1, ...(analytics?.eventTypes.map((item) => item.count) ?? [1]));
  const maxTimelineCount = Math.max(1, ...(analytics?.timeline.map((item) => item.count) ?? [1]));
  const errorRate = analytics?.totalEvents ? (analytics.errorEvents / analytics.totalEvents) * 100 : 0;
  const timeline = useMemo(() => analytics?.timeline.slice(-24) ?? [], [analytics]);

  const loadAnalytics = async (windowHours = hours) => {
    setLoading(true);
    setMessage("");
    try {
      setAnalytics(await getAnalytics(windowHours));
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "日志统计加载失败");
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void getLeaderboard().then(setItems).catch((error: unknown) => setMessage(error instanceof Error ? error.message : "排行榜加载失败"));
    const timer = window.setInterval(() => setStats(telemetry.stats()), 1_500);
    return () => window.clearInterval(timer);
  }, []);

  useEffect(() => { void loadAnalytics(hours); }, [hours]);

  return (
    <div className="space-y-5">
      <section className="glass-panel overflow-hidden p-6">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div>
            <p className="eyebrow mb-2">ECS → OpenSearch</p>
            <h2 className="text-2xl font-bold">性能日志统计</h2>
            <p className="mt-2 text-sm text-slate-400">性能 SDK 上报，经 SQS 聚合、S3 归档和 Fargate 清洗后的真实云端数据。</p>
          </div>
          <div className="flex items-center gap-2">
            {[1, 24, 72, 168].map((value) => <button key={value} type="button" onClick={() => setHours(value)} className={`rounded-lg border px-3 py-2 text-sm ${hours === value ? "border-mint bg-mint/15 text-mint" : "border-line text-slate-400 hover:text-white"}`}>{value === 1 ? "1 小时" : `${value / 24} 天`}</button>)}
            <button className="primary-button !py-2" type="button" disabled={loading} onClick={() => void loadAnalytics()}>{loading ? "查询中" : "刷新"}</button>
          </div>
        </div>
        <div className="mt-5 flex flex-wrap gap-x-6 gap-y-2 border-t border-line pt-4 text-xs text-slate-500">
          <span><i className="mr-2 inline-block size-2 rounded-full bg-mint" />OpenSearch 聚合查询</span>
          <span>时间窗口：最近 {hours} 小时</span>
          <span>更新时间：{analytics ? new Date(analytics.generatedAt).toLocaleString() : "等待数据"}</span>
        </div>
      </section>

      <section className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <MetricCard label="日志事件" value={analytics?.totalEvents ?? "—"} hint="清洗后事件总量" tone="mint" />
        <MetricCard label="独立会话" value={analytics?.uniqueSessions ?? "—"} hint="按 sessionId 去重" tone="cyan" />
        <MetricCard label="错误事件" value={analytics?.errorEvents ?? "—"} hint={`错误率 ${errorRate.toFixed(2)}%`} tone={errorRate > 2 ? "rose" : "amber"} />
        <MetricCard label="API 平均耗时" value={analytics ? `${analytics.averageApiDurationMs.toFixed(0)} ms` : "—"} hint="前端真实请求耗时" tone="violet" />
      </section>

      <section className="grid gap-5 xl:grid-cols-[1.2fr_.8fr]">
        <article className="glass-panel p-6">
          <div className="mb-6 flex items-end justify-between gap-3"><div><p className="eyebrow mb-1">Timeline</p><h3 className="text-xl font-bold">事件趋势</h3></div><span className="text-xs text-slate-500">红色表示错误</span></div>
          {timeline.length ? <div className="flex h-56 items-end gap-1.5 border-b border-line px-1">
            {timeline.map((point) => <div key={point.time} className="group relative flex h-full min-w-1 flex-1 items-end">
              <div className="relative w-full rounded-t bg-cyan-400/65 transition hover:bg-cyan-300" style={{ height: `${Math.max(3, (point.count / maxTimelineCount) * 100)}%` }}>
                {point.errorCount > 0 && <div className="absolute inset-x-0 bottom-0 rounded-t bg-rose-400" style={{ height: `${Math.max(6, (point.errorCount / Math.max(1, point.count)) * 100)}%` }} />}
              </div>
              <div className="pointer-events-none absolute bottom-full left-1/2 z-10 mb-2 hidden -translate-x-1/2 whitespace-nowrap rounded bg-black px-2 py-1 text-xs group-hover:block">{new Date(point.time).toLocaleString()} · {point.count} 条 · {point.errorCount} 错误</div>
            </div>)}
          </div> : <EmptyState text="当前时间窗口暂无清洗数据" />}
        </article>

        <article className="glass-panel p-6">
          <div className="mb-5"><p className="eyebrow mb-1">Distribution</p><h3 className="text-xl font-bold">事件类型分布</h3></div>
          <div className="space-y-3">
            {analytics?.eventTypes.length ? analytics.eventTypes.slice(0, 9).map((event) => <div key={event.name}>
              <div className="mb-1 flex justify-between gap-3 text-sm"><span className="truncate text-slate-300">{EVENT_LABELS[event.name] ?? event.name}</span><strong>{event.count}</strong></div>
              <div className="h-2 overflow-hidden rounded-full bg-ink"><div className="h-full rounded-full bg-gradient-to-r from-mint to-cyan-400" style={{ width: `${Math.max(2, (event.count / maxEventCount) * 100)}%` }} /></div>
            </div>) : <EmptyState text="等待事件进入 OpenSearch" />}
          </div>
        </article>
      </section>

      <section className="grid gap-5 lg:grid-cols-[1fr_1fr]">
        <article className="glass-panel p-6">
          <div className="mb-5"><p className="eyebrow mb-1">Core Web Vitals</p><h3 className="text-xl font-bold">真实用户体验</h3></div>
          <div className="grid gap-3 sm:grid-cols-2">
            {analytics?.webVitals.length ? analytics.webVitals.map((vital) => <div key={vital.name} className="rounded-xl border border-line bg-ink/70 p-4">
              <div className="flex items-center justify-between"><strong className="text-lg text-mint">{vital.name}</strong><span className="text-xs text-slate-500">{vital.count} 次采样</span></div>
              <div className="mt-2 text-2xl font-bold">{formatVital(vital.name, vital.average)}</div>
            </div>) : <EmptyState text="访问游戏后将生成 FCP、LCP、CLS、INP" />}
          </div>
        </article>

        <article className="glass-panel p-6">
          <div className="mb-5"><p className="eyebrow mb-1">Browser SDK</p><h3 className="text-xl font-bold">当前会话上报状态</h3></div>
          <dl className="grid grid-cols-3 gap-3">
            <StatusItem label="已发送" value={String(stats.sent)} />
            <StatusItem label="待发送" value={String(stats.queued)} />
            <StatusItem label="SDK" value={sdkLabel} alert={stats.status === "error"} />
          </dl>
          <p className="mt-4 break-words text-sm text-slate-500">{stats.lastError || (stats.lastSuccessAt ? `最近成功 ${new Date(stats.lastSuccessAt).toLocaleTimeString()}` : "等待首个上报批次")}</p>
          <div className="mt-5 grid grid-cols-4 gap-2 text-center text-xs text-slate-500"><span>SDK</span><span>S3</span><span>ECS</span><span>OpenSearch</span>{[0, 1, 2, 3].map((step) => <div key={step} className="relative h-1 rounded-full bg-mint shadow-[0_0_8px_#5eead4]" />)}</div>
        </article>
      </section>

      <section className="glass-panel overflow-x-auto p-6">
        <div className="mb-4 flex items-center justify-between"><div><p className="eyebrow mb-1">Business</p><h2 className="text-xl font-bold">全球排行榜</h2></div></div>
        <table className="w-full border-collapse text-left">
          <thead><tr className="text-xs uppercase text-slate-500"><th className="border-b border-line p-3">#</th><th className="border-b border-line p-3">玩家</th><th className="border-b border-line p-3">分数</th><th className="border-b border-line p-3">更新时间</th></tr></thead>
          <tbody>{items.map((item, index) => <tr key={item.playerName}><td className="border-b border-line p-3">{index + 1}</td><td className="border-b border-line p-3">{item.playerName}</td><td className="border-b border-line p-3 font-bold text-amber">{item.score}</td><td className="border-b border-line p-3 text-slate-400">{new Date(item.updatedAt).toLocaleString()}</td></tr>)}</tbody>
        </table>
        <p className="mt-3 min-h-5 text-sm text-amber" role="status">{message}</p>
      </section>
    </div>
  );
}

function MetricCard({ label, value, hint, tone }: { label: string; value: string | number; hint: string; tone: "mint" | "cyan" | "amber" | "rose" | "violet" }) {
  const tones = { mint: "text-mint", cyan: "text-cyan-300", amber: "text-amber", rose: "text-rose-400", violet: "text-violet-300" };
  return <article className="glass-panel p-5"><span className="text-sm text-slate-400">{label}</span><strong className={`mt-2 block text-3xl ${tones[tone]}`}>{value}</strong><small className="mt-2 block text-slate-500">{hint}</small></article>;
}

function StatusItem({ label, value, alert = false }: { label: string; value: string; alert?: boolean }) {
  return <div className="rounded-xl border border-line bg-ink/70 p-3"><dt className="text-xs text-slate-500">{label}</dt><dd className={`mt-2 truncate text-lg font-bold ${alert ? "text-rose-400" : "text-mint"}`}>{value}</dd></div>;
}

function EmptyState({ text }: { text: string }) {
  return <div className="grid min-h-28 place-items-center rounded-xl border border-dashed border-line px-4 text-center text-sm text-slate-500">{text}</div>;
}

function formatVital(name: string, value: number): string {
  return name === "CLS" ? value.toFixed(3) : `${value.toFixed(0)} ms`;
}
