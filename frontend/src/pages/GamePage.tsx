import { useCallback, useState } from "react";
import { GameCanvas } from "../components/GameCanvas";
import { submitScore } from "../lib/api";
import { telemetry } from "../lib/telemetry";

export function GamePage() {
  const [score, setScore] = useState(0);
  const [playerName, setPlayerName] = useState("cloud-player");
  const [bestScore, setBestScore] = useState(() => Number(localStorage.getItem("aiops.bestScore") ?? 0));
  const [message, setMessage] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const handleScoreChange = useCallback((nextScore: number) => setScore(nextScore), []);

  const handleSubmit = async () => {
    setSubmitting(true);
    setMessage("");
    try {
      const result = await submitScore(playerName.trim(), score);
      const nextBest = Math.max(bestScore, score);
      localStorage.setItem("aiops.bestScore", String(nextBest));
      setBestScore(nextBest);
      setMessage(result.updated ? "成绩已更新。" : "已有更高成绩，本次未覆盖。");
      telemetry.track("score_submitted", { score, updated: result.updated });
    } catch (error) {
      const text = error instanceof Error ? error.message : "提交失败";
      setMessage(text);
      telemetry.track("score_submit_failed", { message: text });
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <section className="grid justify-center gap-5 lg:grid-cols-[minmax(360px,540px)_minmax(280px,340px)] lg:items-start">
      <GameCanvas onScoreChange={handleScoreChange} />
      <aside className="glass-panel p-6">
        <p className="mb-6 font-mono text-xs font-semibold uppercase text-mint"><span className="mr-2 inline-block size-2 rounded-full bg-mint shadow-[0_0_12px_#5eead4]" />telemetry online</p>
        <h2 className="mb-2 text-xl font-bold">数据风暴生存战</h2>
        <p className="mb-5 leading-7 text-slate-400">竖屏自动火力已经就绪。击毁敌机和障碍，拾取数据晶体修复机体，连续击杀会快速放大得分。</p>
        <div className="mb-5 grid grid-cols-2 gap-2 text-xs">
          <div className="rounded-lg border border-line bg-ink/70 p-3"><span className="block font-bold text-mint">拖动 / WASD</span><span className="text-slate-500">移动飞船</span></div>
          <div className="rounded-lg border border-line bg-ink/70 p-3"><span className="block font-bold text-mint">自动锁定</span><span className="text-slate-500">持续开火</span></div>
          <div className="col-span-2 rounded-lg border border-violet-500/30 bg-violet-500/10 p-3"><span className="block font-bold text-violet-300">双击 / SHIFT 冲刺</span><span className="text-slate-500">短暂无敌并穿越包围</span></div>
        </div>
        <dl className="mb-6 divide-y divide-line">
          <div className="flex justify-between py-3"><dt className="text-slate-400">本局得分</dt><dd className="font-bold">{score}</dd></div>
          <div className="flex justify-between py-3"><dt className="text-slate-400">最高分</dt><dd className="font-bold">{bestScore}</dd></div>
        </dl>
        <label className="grid gap-2 text-sm text-slate-400">玩家代号
          <input className="rounded-lg border border-line bg-ink px-3 py-2.5 text-white outline-none focus:border-mint" maxLength={24} value={playerName} onChange={(event) => setPlayerName(event.target.value)} />
        </label>
        <button className="primary-button mt-3 w-full" type="button" disabled={submitting || !playerName.trim()} onClick={handleSubmit}>{submitting ? "提交中…" : "提交成绩"}</button>
        <p className="mt-3 min-h-5 text-sm text-amber" role="status">{message}</p>
      </aside>
    </section>
  );
}
