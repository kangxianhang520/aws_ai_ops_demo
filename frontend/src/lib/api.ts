import { config } from "./config";
import { telemetry } from "./telemetry";

export interface LeaderboardItem {
  playerName: string;
  score: number;
  updatedAt: string;
}

export interface ScoreResult {
  updated: boolean;
  playerName: string;
  score: number;
}

export interface AnalyticsSummary {
  generatedAt: string;
  hours: number;
  totalEvents: number;
  uniqueSessions: number;
  errorEvents: number;
  averageApiDurationMs: number;
  eventTypes: Array<{ name: string; count: number }>;
  timeline: Array<{ time: string; count: number; errorCount: number }>;
  webVitals: Array<{ name: string; average: number; count: number }>;
}

export interface OpsStatusSummary {
  generatedAt: string;
  alarms: Array<{
    name: string;
    state: "OK" | "ALARM" | "INSUFFICIENT_DATA" | string;
    description: string;
    reason: string;
    updatedAt: string;
  }>;
  incidents: Array<{
    alarmName: string;
    status: "open" | "recovered" | string;
    analysis: string;
    issueNumber: number;
    issueUrl: string;
    issueStatus: string;
    openedAt: string;
    recoveredAt?: string;
    rollbackRecommended: boolean;
    rollbackTargetSha?: string;
  }>;
  deployment: {
    currentSha: string;
    previousSha: string;
    deployedAt: string;
    repositoryUrl: string;
  };
}

const DEFAULT_REQUEST_TIMEOUT_MS = 8_000;
const DASHBOARD_REQUEST_TIMEOUT_MS = 20_000;

async function request<T>(path: string, init?: RequestInit, timeoutMs = DEFAULT_REQUEST_TIMEOUT_MS): Promise<T> {
  if (!config.apiBaseUrl) throw new Error("请先配置 VITE_API_BASE_URL");
  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), timeoutMs);
  const startedAt = performance.now();
  const method = init?.method ?? "GET";
  let status = 0;
  let response: Response;
  try {
    response = await fetch(`${config.apiBaseUrl}${path}`, { ...init, signal: controller.signal });
    status = response.status;
  } catch (error) {
    telemetry.track("api_error", { endpoint: path.split("?")[0], method, message: error instanceof Error ? error.message : "network error" });
    if (error instanceof DOMException && error.name === "AbortError") throw new Error("接口请求超时");
    throw new Error("接口不可用，请确认本地 Go API 或 AWS 环境已启动");
  } finally {
    window.clearTimeout(timeout);
    telemetry.track("api_performance", {
      endpoint: path.split("?")[0], method, status,
      durationMs: Math.round(performance.now() - startedAt),
      success: status >= 200 && status < 400,
    });
  }
  const rawBody = await response.text();
  let payload: T & { message?: string };
  try {
    payload = JSON.parse(rawBody) as T & { message?: string };
  } catch {
    throw new Error(response.ok ? "接口返回了无效数据" : `请求失败 (${response.status})`);
  }
  if (!response.ok) throw new Error(payload.message ?? `请求失败 (${response.status})`);
  return payload;
}

export function submitScore(playerName: string, score: number): Promise<ScoreResult> {
  return request<ScoreResult>("/score", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ requestId: crypto.randomUUID(), playerName, score }),
  });
}

export async function getLeaderboard(limit = 20): Promise<LeaderboardItem[]> {
  const result = await request<{ items: LeaderboardItem[] }>(`/leaderboard?limit=${limit}`, undefined, DASHBOARD_REQUEST_TIMEOUT_MS);
  return result.items;
}

export function getAnalytics(hours = 24): Promise<AnalyticsSummary> {
  return request<AnalyticsSummary>(`/analytics?hours=${hours}`, undefined, DASHBOARD_REQUEST_TIMEOUT_MS);
}

export function getOpsStatus(): Promise<OpsStatusSummary> {
  return request<OpsStatusSummary>("/ops/status", undefined, DASHBOARD_REQUEST_TIMEOUT_MS);
}
