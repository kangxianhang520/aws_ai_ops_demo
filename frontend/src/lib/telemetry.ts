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
  private clsValue = 0;
  private lcpValue = 0;
  private inpValue = 0;
  private longTaskCount = 0;
  private longTaskDuration = 0;
  private performanceFinalized = false;

  constructor() {
    window.setInterval(() => void this.flush(), config.telemetryFlushMs);
    window.addEventListener("error", (event) => {
      if (event.message) this.track("frontend_error", { message: event.message, file: event.filename, line: event.lineno });
    });
    window.addEventListener("error", (event) => {
      const target = event.target as (HTMLElement & { src?: string; href?: string }) | null;
      if (!target || target === document.documentElement) return;
      const url = target.src || target.href;
      if (url) this.track("resource_error", { tag: target.tagName.toLowerCase(), url: url.slice(0, 500) });
    }, true);
    window.addEventListener("unhandledrejection", (event) => this.track("unhandled_rejection", {
      reason: String(event.reason),
    }));
    this.startPerformanceCollection();
    window.addEventListener("pagehide", () => {
      this.finalizePerformance();
      this.flushWithBeacon();
    });
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "hidden") this.finalizePerformance();
    });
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

  private startPerformanceCollection(): void {
    window.addEventListener("load", () => window.setTimeout(() => {
      const navigation = performance.getEntriesByType("navigation")[0] as PerformanceNavigationTiming | undefined;
      if (!navigation) return;
      this.track("navigation_performance", {
        dnsMs: Math.round(navigation.domainLookupEnd - navigation.domainLookupStart),
        connectMs: Math.round(navigation.connectEnd - navigation.connectStart),
        ttfbMs: Math.round(navigation.responseStart - navigation.requestStart),
        domInteractiveMs: Math.round(navigation.domInteractive - navigation.startTime),
        loadMs: Math.round(navigation.loadEventEnd - navigation.startTime),
        transferBytes: navigation.transferSize,
      });
    }, 0), { once: true });

    this.observe("paint", (entry) => {
      if (entry.name === "first-contentful-paint") this.trackWebVital("FCP", entry.startTime);
    });
    this.observe("largest-contentful-paint", (entry) => {
      this.lcpValue = Math.max(this.lcpValue, entry.startTime);
    });
    this.observe("layout-shift", (entry) => {
      const shift = entry as PerformanceEntry & { value?: number; hadRecentInput?: boolean };
      if (!shift.hadRecentInput) this.clsValue += shift.value ?? 0;
    });
    this.observe("event", (entry) => {
      const interaction = entry as PerformanceEntry & { interactionId?: number };
      if (interaction.interactionId) this.inpValue = Math.max(this.inpValue, entry.duration);
    }, 40);
    this.observe("longtask", (entry) => {
      this.longTaskCount += 1;
      this.longTaskDuration += entry.duration;
    });
  }

  private observe(type: string, callback: (entry: PerformanceEntry) => void, durationThreshold?: number): void {
    if (!("PerformanceObserver" in window) || !PerformanceObserver.supportedEntryTypes.includes(type)) return;
    try {
      const observer = new PerformanceObserver((list) => list.getEntries().forEach(callback));
      observer.observe({ type, buffered: true, ...(durationThreshold ? { durationThreshold } : {}) } as PerformanceObserverInit);
    } catch {
      // Older browsers simply skip unsupported performance entry types.
    }
  }

  private finalizePerformance(): void {
    if (this.performanceFinalized) return;
    this.performanceFinalized = true;
    if (this.lcpValue > 0) this.trackWebVital("LCP", this.lcpValue);
    this.trackWebVital("CLS", this.clsValue);
    if (this.inpValue > 0) this.trackWebVital("INP", this.inpValue);
    if (this.longTaskCount > 0) this.track("long_task_summary", {
      count: this.longTaskCount,
      durationMs: Math.round(this.longTaskDuration),
    });
  }

  private trackWebVital(metricName: "FCP" | "LCP" | "CLS" | "INP", value: number): void {
    const scale = metricName === "CLS" ? 1_000_000 : 1_000;
    this.track("web_vital", {
      metricName,
      metricValueScaled: Math.round(value * scale),
      rating: vitalRating(metricName, value),
    });
  }
}

function vitalRating(metric: "FCP" | "LCP" | "CLS" | "INP", value: number): "good" | "needs-improvement" | "poor" {
  const thresholds = {
    FCP: [1_800, 3_000],
    LCP: [2_500, 4_000],
    CLS: [0.1, 0.25],
    INP: [200, 500],
  }[metric];
  return value <= thresholds[0] ? "good" : value <= thresholds[1] ? "needs-improvement" : "poor";
}

const telemetryWindow = window as Window & { __AI_OPS_TELEMETRY__?: TelemetryClient };
export const telemetry = telemetryWindow.__AI_OPS_TELEMETRY__ ??= new TelemetryClient();
