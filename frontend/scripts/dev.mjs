import { spawn } from "node:child_process";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const frontendDir = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const backendDir = resolve(frontendDir, "../backend");

const api = spawn("go", ["run", "./cmd/devserver"], {
  cwd: backendDir,
  env: { ...process.env, PORT: "8080" },
  stdio: "inherit",
});
const web = spawn("pnpm", ["exec", "vite", "--host", "127.0.0.1"], {
  cwd: frontendDir,
  stdio: "inherit",
});

let stopping = false;
function stop(exitCode = 0) {
  if (stopping) return;
  stopping = true;
  api.kill("SIGTERM");
  web.kill("SIGTERM");
  setTimeout(() => process.exit(exitCode), 150).unref();
}

api.on("error", (error) => {
  console.error("无法启动 Go API:", error.message);
  stop(1);
});
web.on("error", (error) => {
  console.error("无法启动 Vite:", error.message);
  stop(1);
});
api.on("exit", (code, signal) => {
  if (!stopping) {
    console.error(`Go API 已退出 (${signal ?? code ?? "unknown"})`);
    stop(code ?? 1);
  }
});
web.on("exit", (code, signal) => {
  if (!stopping) {
    console.error(`Vite 已退出 (${signal ?? code ?? "unknown"})`);
    stop(code ?? 1);
  }
});

process.on("SIGINT", () => stop(0));
process.on("SIGTERM", () => stop(0));
