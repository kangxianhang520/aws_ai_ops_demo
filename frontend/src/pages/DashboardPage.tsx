import { useEffect, useState } from "react";
import { getLeaderboard, type LeaderboardItem } from "../lib/api";
import { telemetry } from "../lib/telemetry";

export function DashboardPage() {
  const [items, setItems] = useState<LeaderboardItem[]>([]);
  const [message, setMessage] = useState("");
  const [loading, setLoading] = useState(false);
  const [stats, setStats] = useState(() => telemetry.stats());
  const sdkLabel = stats.status === "healthy" ? "正常" : stats.status === "error" ? "异常" : stats.status === "unconfigured" ? "未配置" : "等待上报";
  const sdkHint = stats.lastError || (stats.lastSuccessAt ? `最近成功 ${new Date(stats.lastSuccessAt).toLocaleTimeString()}` : "等待首个批次");

  const load = async () => {
    setLoading(true);
    setMessage("");
    try {
      const result = await getLeaderboard();
      setItems(result);
      if (result.length === 0) setMessage("暂无成绩。");
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "排行榜加载失败");
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => setStats(telemetry.stats()), 1_500);
    return () => window.clearInterval(timer);
  }, []);

  return (
    <div className="space-y-5">
      <section className="grid gap-4 md:grid-cols-3">
        {[["日志发送", stats.sent, "当前浏览器会话"], ["待发送", stats.queued, "本地缓冲队列"], ["SDK 状态", sdkLabel, sdkHint]].map(([label, value, hint]) => (
          <article key={label} className="glass-panel grid gap-2 p-5"><span className="text-slate-400">{label}</span><strong className={`text-3xl ${label === "SDK 状态" && stats.status === "error" ? "text-rose-400" : "text-mint"}`}>{value}</strong><small className="break-words text-slate-500">{hint}</small></article>
        ))}
      </section>
      <section className="glass-panel overflow-x-auto p-6">
        <div className="mb-4 flex items-center justify-between"><h2 className="text-xl font-bold">全球排行榜</h2><button className="primary-button px-4 py-2" type="button" disabled={loading} onClick={() => void load()}>{loading ? "刷新中…" : "刷新"}</button></div>
        <table className="w-full border-collapse text-left">
          <thead><tr className="text-xs uppercase text-slate-500"><th className="border-b border-line p-3">#</th><th className="border-b border-line p-3">玩家</th><th className="border-b border-line p-3">分数</th><th className="border-b border-line p-3">更新时间</th></tr></thead>
          <tbody>{items.map((item, index) => <tr key={item.playerName}><td className="border-b border-line p-3">{index + 1}</td><td className="border-b border-line p-3">{item.playerName}</td><td className="border-b border-line p-3 font-bold text-amber">{item.score}</td><td className="border-b border-line p-3 text-slate-400">{new Date(item.updatedAt).toLocaleString()}</td></tr>)}</tbody>
        </table>
        <p className="mt-3 min-h-5 text-sm text-amber" role="status">{message}</p>
      </section>
    </div>
  );
}
