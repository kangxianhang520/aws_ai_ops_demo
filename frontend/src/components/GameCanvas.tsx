import { useEffect, useRef } from "react";
import { createGame } from "../game/createGame";

interface GameCanvasProps {
  onScoreChange: (score: number) => void;
}

export function GameCanvas({ onScoreChange }: GameCanvasProps) {
  const containerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!containerRef.current) return;
    const game = createGame(containerRef.current, { onScoreChange });
    return () => game.destroy(true);
  }, [onScoreChange]);

  return <div ref={containerRef} className="glass-panel game-frame aspect-[9/16] w-full max-w-[540px] touch-none overflow-hidden" aria-label="Starlight Runner 竖屏游戏区域" />;
}
