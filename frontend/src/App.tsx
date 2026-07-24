import { lazy, Suspense } from "react";
import { NavLink, Route, Routes } from "react-router-dom";

const GamePage = lazy(() => import("./pages/GamePage").then((module) => ({ default: module.GamePage })));
const DashboardPage = lazy(() => import("./pages/DashboardPage").then((module) => ({ default: module.DashboardPage })));

export default function App() {
  const linkClass = ({ isActive }: { isActive: boolean }) => isActive ? "text-mint" : "text-slate-400 transition hover:text-white";
  return (
    <main className="mx-auto min-h-screen w-[min(1180px,calc(100%-40px))] py-10">
      <header className="mb-8 flex flex-wrap items-end justify-between gap-5">
        <div><p className="eyebrow mb-1">AWS AI OPS LAB</p><h1 className="text-4xl font-bold tracking-[-0.05em] sm:text-6xl">Cloud Runner</h1></div>
        <nav className="flex gap-6 font-semibold"><NavLink className={linkClass} to="/">游戏</NavLink><NavLink className={linkClass} to="/dashboard">运行看板</NavLink></nav>
      </header>
      <Suspense fallback={<div className="glass-panel p-8 text-slate-400">页面加载中…</div>}>
        <Routes><Route path="/" element={<GamePage />} /><Route path="/dashboard" element={<DashboardPage />} /></Routes>
      </Suspense>
    </main>
  );
}
