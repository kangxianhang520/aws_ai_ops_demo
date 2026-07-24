import { init, type TelemetryClient } from "@aiops/telemetry-sdk";
import { config } from "./config";

const telemetryWindow = window as Window & { __AI_OPS_TELEMETRY__?: TelemetryClient };

export const telemetry = telemetryWindow.__AI_OPS_TELEMETRY__ ??= init({
  endpoint: config.apiBaseUrl ? `${config.apiBaseUrl}/telemetry` : "",
  flushIntervalMs: config.telemetryFlushMs,
  batchSize: config.telemetryBatchSize,
});

export type { TelemetryAttributes, TelemetryClient, TelemetryEvent, TelemetryInitConfig, TelemetryStats } from "@aiops/telemetry-sdk";
