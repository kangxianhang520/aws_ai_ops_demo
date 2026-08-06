import { lazy, Suspense } from "react";
import { NavLink, Route, Routes } from "react-router-dom";

const GamePage = lazy(() => import("./pages/GamePage").then((module) => ({ default: module.GamePage })));
const DashboardPage = lazy(() => import("./pages/DashboardPage").then((module) => ({ default: module.DashboardPage })));

export default function App() {
  const linkClass = ({ isActive }: { isActive: boolean }) => isActive ? "nav-link nav-link-active" : "nav-link";
  return (
    <main className="mx-auto min-h-screen w-[min(1180px,calc(100%-40px))] py-10">
      <header className="mb-8 flex flex-wrap items-end justify-between gap-5">
        <div className="brand-lockup">
          <p className="eyebrow mb-1">AWS AI OPS · MAGIC FLIGHT</p>
          <h1 className="brand-title text-4xl font-bold tracking-[-0.05em] sm:text-6xl">Starlight Runner</h1>
          <p className="mt-2 text-sm text-[#97738d]">穿越粉晶云海，收集属于你的星光。</p>
        </div>
        <nav className="nav-pill flex gap-2 font-semibold"><NavLink className={linkClass} to="/">星愿巡航</NavLink><NavLink className={linkClass} to="/dashboard">星云看板</NavLink></nav>
      </header>
      <Suspense fallback={<div className="glass-panel p-8 text-[#97738d]">正在召唤星光…</div>}>
        <Routes><Route path="/" element={<GamePage />} /><Route path="/dashboard" element={<DashboardPage />} /></Routes>
      </Suspense>
    </main>
  );
}
