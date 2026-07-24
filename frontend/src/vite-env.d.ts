/// <reference types="vite/client" />

interface Window {
  __APP_CONFIG__?: {
    apiBaseUrl?: string;
    telemetryFlushMs?: number;
    telemetryBatchSize?: number;
  };
}
