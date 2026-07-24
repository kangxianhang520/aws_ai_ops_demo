import { config } from "./config";

export type TelemetryAttributes = Record<string, string | number | boolean | null>;

export interface TelemetryEvent {
  requestId: string;
  sessionId: string;
  type: string;
  occurredAt: string;
  page: string;
  attributes: TelemetryAttributes;
}

const QUEUE_KEY = "aiops.telemetry.queue.v1";
const SENT_KEY = "aiops.telemetry.sent.v1";

function readQueue(): TelemetryEvent[] {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(QUEUE_KEY) ?? "[]");
    return Array.isArray(value) ? (value as TelemetryEvent[]) : [];
  } catch {
    return [];
  }
}

class TelemetryClient {
  private queue = readQueue();
  private readonly sessionId = crypto.randomUUID();
  private flushing = false;
  private lastError = "";
  private lastSuccessAt = "";

  constructor() {
    window.setInterval(() => void this.flush(), config.telemetryFlushMs);
    window.addEventListener("error", (event) => this.track("frontend_error", {
      message: event.message,
      file: event.filename,
      line: event.lineno,
    }));
    window.addEventListener("unhandledrejection", (event) => this.track("unhandled_rejection", {
      reason: String(event.reason),
    }));
    window.addEventListener("pagehide", () => this.flushWithBeacon());
  }

  track(type: string, attributes: TelemetryAttributes = {}): void {
    this.queue.push({
      requestId: crypto.randomUUID(),
      sessionId: this.sessionId,
      type,
      occurredAt: new Date().toISOString(),
      page: location.pathname,
      attributes,
    });
    this.persist();
    if (this.queue.length >= config.telemetryBatchSize) void this.flush();
  }

  stats(): { queued: number; sent: number; status: "unconfigured" | "waiting" | "healthy" | "error"; lastError: string; lastSuccessAt: string } {
    const status = !config.apiBaseUrl ? "unconfigured" : this.lastError ? "error" : this.lastSuccessAt ? "healthy" : "waiting";
    return { queued: this.queue.length, sent: Number(localStorage.getItem(SENT_KEY) ?? 0), status, lastError: this.lastError, lastSuccessAt: this.lastSuccessAt };
  }

  async flush(): Promise<void> {
    if (!config.apiBaseUrl || this.queue.length === 0 || this.flushing) return;
    this.flushing = true;
    const batch = this.queue.slice(0, config.telemetryBatchSize);
    try {
      const response = await fetch(`${config.apiBaseUrl}/telemetry`, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ schemaVersion: 1, events: batch }),
      });
      if (!response.ok) throw new Error(`telemetry HTTP ${response.status}`);
      this.lastError = "";
      this.lastSuccessAt = new Date().toISOString();
      this.markSent(batch.length);
    } catch (error) {
      this.lastError = error instanceof Error ? error.message : "telemetry unavailable";
      // Keep the original requestIds and retry this batch later.
    } finally {
      this.flushing = false;
    }
  }

  private flushWithBeacon(): void {
    if (!config.apiBaseUrl || this.queue.length === 0) return;
    const batch = this.queue.slice(0, config.telemetryBatchSize);
    const payload = new Blob(
      [JSON.stringify({ schemaVersion: 1, events: batch })],
      { type: "application/json" },
    );
    if (navigator.sendBeacon(`${config.apiBaseUrl}/telemetry`, payload)) {
      this.lastError = "";
      this.lastSuccessAt = new Date().toISOString();
      this.markSent(batch.length);
    }
  }

  private markSent(count: number): void {
    this.queue.splice(0, count);
    localStorage.setItem(SENT_KEY, String(this.stats().sent + count));
    this.persist();
  }

  private persist(): void {
    this.queue = this.queue.slice(-500);
    localStorage.setItem(QUEUE_KEY, JSON.stringify(this.queue));
  }
}

const telemetryWindow = window as Window & { __AI_OPS_TELEMETRY__?: TelemetryClient };
export const telemetry = telemetryWindow.__AI_OPS_TELEMETRY__ ??= new TelemetryClient();
