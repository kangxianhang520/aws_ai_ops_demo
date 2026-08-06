import { useCallback, useState } from "react";
import { GameCanvas } from "../components/GameCanvas";
import { submitScore } from "../lib/api";
import { telemetry } from "../lib/telemetry";

export function GamePage() {
  const [score, setScore] = useState(0);
  const [playerName, setPlayerName] = useState("starlight-girl");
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
      <aside className="glass-panel game-guide p-6">
        <p className="mb-6 font-mono text-xs font-semibold uppercase text-mint"><span className="mr-2 inline-block size-2 rounded-full bg-mint shadow-[0_0_12px_#e879b9]" />starlight telemetry online</p>
        <p className="mb-2 text-2xl">☾⋆⁺₊✧</p>
        <h2 className="mb-2 text-2xl font-bold text-[#6d3e74]">星辉魔法巡航</h2>
        <p className="mb-5 leading-7 text-slate-400">驾驶粉晶星舰守护云端城堡。击退暗夜蝶与月兔舰，收集星愿水晶修复能量，连续净化会绽放华丽连击。</p>
        <div className="mb-5 grid grid-cols-2 gap-2 text-xs">
          <div className="guide-card p-3"><span className="block font-bold text-mint">拖动 / WASD</span><span className="text-slate-500">驾驭星舰</span></div>
          <div className="guide-card p-3"><span className="block font-bold text-mint">自动锁定</span><span className="text-slate-500">星光连射</span></div>
          <div className="guide-card guide-card-violet col-span-2 p-3"><span className="block font-bold text-violet-500">双击 / SHIFT 闪耀冲刺</span><span className="text-slate-500">短暂无敌，化作流星穿越包围</span></div>
        </div>
        <dl className="mb-6 divide-y divide-line">
          <div className="flex justify-between py-3"><dt className="text-slate-400">本局得分</dt><dd className="font-bold">{score}</dd></div>
          <div className="flex justify-between py-3"><dt className="text-slate-400">最高分</dt><dd className="font-bold">{bestScore}</dd></div>
        </dl>
        <label className="grid gap-2 text-sm text-slate-400">星愿昵称
          <input className="rounded-xl border border-line bg-white/70 px-3 py-2.5 text-[#513d5e] outline-none transition focus:border-mint focus:ring-4 focus:ring-pink-200/50" maxLength={24} value={playerName} onChange={(event) => setPlayerName(event.target.value)} />
        </label>
        <button className="primary-button mt-3 w-full" type="button" disabled={submitting || !playerName.trim()} onClick={handleSubmit}>{submitting ? "封存星愿中…" : "封存本局星愿 ✦"}</button>
        <p className="mt-3 min-h-5 text-sm text-amber" role="status">{message}</p>
      </aside>
    </section>
  );
}
