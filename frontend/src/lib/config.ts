const runtime = window.__APP_CONFIG__ ?? {};
const defaultApiBaseUrl = import.meta.env.DEV ? "/api" : "";

export const config = {
  apiBaseUrl: (runtime.apiBaseUrl ?? import.meta.env.VITE_API_BASE_URL ?? defaultApiBaseUrl).replace(/\/$/, ""),
  telemetryFlushMs: Number(runtime.telemetryFlushMs ?? 10_000),
  telemetryBatchSize: Number(runtime.telemetryBatchSize ?? 20),
};
