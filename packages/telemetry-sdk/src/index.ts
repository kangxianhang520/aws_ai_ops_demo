export type TelemetryAttributes = Record<string, string | number | boolean | null>;

export interface TelemetryEvent {
  requestId: string;
  sessionId: string;
  type: string;
  occurredAt: string;
  page: string;
  attributes: TelemetryAttributes;
}

export interface TelemetryInitConfig {
  endpoint: string;
  flushIntervalMs?: number;
  batchSize?: number;
  maxQueueSize?: number;
  storagePrefix?: string;
}

export interface TelemetryStats {
  queued: number;
  sent: number;
  status: "unconfigured" | "waiting" | "healthy" | "error";
  lastError: string;
  lastSuccessAt: string;
}

export interface TelemetryClient {
  track(type: string, attributes?: TelemetryAttributes): void;
  stats(): TelemetryStats;
  flush(): Promise<void>;
  destroy(): void;
}

const DEFAULT_FLUSH_INTERVAL_MS = 10_000;
const DEFAULT_BATCH_SIZE = 20;
const DEFAULT_MAX_QUEUE_SIZE = 500;

export function init(config: TelemetryInitConfig): TelemetryClient {
  return new BrowserTelemetryClient(normalizeConfig(config));
}

export const initTelemetry = init;

type NormalizedConfig = Required<Omit<TelemetryInitConfig, "storagePrefix">> & { storagePrefix: string };

class BrowserTelemetryClient implements TelemetryClient {
  private readonly queueKey: string;
  private readonly sentKey: string;
  private queue: TelemetryEvent[];
  private readonly sessionId = crypto.randomUUID();
  private readonly intervalId: number;
  private flushing = false;
  private lastError = "";
  private lastSuccessAt = "";
  private clsValue = 0;
  private lcpValue = 0;
  private inpValue = 0;
  private longTaskCount = 0;
  private longTaskDuration = 0;
  private performanceFinalized = false;
  private readonly cleanup: Array<() => void> = [];

  constructor(private readonly config: NormalizedConfig) {
    this.queueKey = `${config.storagePrefix}.queue.v1`;
    this.sentKey = `${config.storagePrefix}.sent.v1`;
    this.queue = this.readQueue();
    this.intervalId = window.setInterval(() => void this.flush(), config.flushIntervalMs);

    this.listen(window, "error", (rawEvent) => {
      const event = rawEvent as ErrorEvent;
      if (event.message) this.track("frontend_error", { message: event.message, file: event.filename, line: event.lineno });
    });
    this.listen(window, "error", (rawEvent) => {
      const event = rawEvent as Event;
      const target = event.target as (HTMLElement & { src?: string; href?: string }) | null;
      if (!target || target === document.documentElement) return;
      const url = target.src || target.href;
      if (url) this.track("resource_error", { tag: target.tagName.toLowerCase(), url: url.slice(0, 500) });
    }, true);
    this.listen(window, "unhandledrejection", (rawEvent) => {
      const event = rawEvent as PromiseRejectionEvent;
      this.track("unhandled_rejection", { reason: String(event.reason) });
    });
    this.startPerformanceCollection();
    this.listen(window, "pagehide", () => {
      this.finalizePerformance();
      this.flushWithBeacon();
    });
    this.listen(document, "visibilitychange", () => {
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
    if (this.queue.length >= this.config.batchSize) void this.flush();
  }

  stats(): TelemetryStats {
    const status = !this.config.endpoint ? "unconfigured" : this.lastError ? "error" : this.lastSuccessAt ? "healthy" : "waiting";
    return {
      queued: this.queue.length,
      sent: Number(localStorage.getItem(this.sentKey) ?? 0),
      status,
      lastError: this.lastError,
      lastSuccessAt: this.lastSuccessAt,
    };
  }

  async flush(): Promise<void> {
    if (!this.config.endpoint || this.queue.length === 0 || this.flushing) return;
    this.flushing = true;
    const batch = this.queue.slice(0, this.config.batchSize);
    try {
      const response = await fetch(this.config.endpoint, {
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
    } finally {
      this.flushing = false;
    }
  }

  destroy(): void {
    window.clearInterval(this.intervalId);
    for (const remove of this.cleanup.splice(0)) remove();
    this.finalizePerformance();
    this.flushWithBeacon();
  }

  private readQueue(): TelemetryEvent[] {
    try {
      const value: unknown = JSON.parse(localStorage.getItem(this.queueKey) ?? "[]");
      return Array.isArray(value) ? (value as TelemetryEvent[]) : [];
    } catch {
      return [];
    }
  }

  private flushWithBeacon(): void {
    if (!this.config.endpoint || this.queue.length === 0) return;
    const batch = this.queue.slice(0, this.config.batchSize);
    const payload = new Blob([JSON.stringify({ schemaVersion: 1, events: batch })], { type: "application/json" });
    if (navigator.sendBeacon(this.config.endpoint, payload)) {
      this.lastError = "";
      this.lastSuccessAt = new Date().toISOString();
      this.markSent(batch.length);
    }
  }

  private markSent(count: number): void {
    this.queue.splice(0, count);
    localStorage.setItem(this.sentKey, String(this.stats().sent + count));
    this.persist();
  }

  private persist(): void {
    this.queue = this.queue.slice(-this.config.maxQueueSize);
    localStorage.setItem(this.queueKey, JSON.stringify(this.queue));
  }

  private startPerformanceCollection(): void {
    this.listen(window, "load", () => window.setTimeout(() => {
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
      this.cleanup.push(() => observer.disconnect());
    } catch {
      // Unsupported performance entry types are optional.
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

  private listen(target: Window | Document, type: string, listener: EventListener, options?: AddEventListenerOptions | boolean): void {
    target.addEventListener(type, listener, options);
    this.cleanup.push(() => target.removeEventListener(type, listener, options));
  }
}

function normalizeConfig(config: TelemetryInitConfig): NormalizedConfig {
  return {
    endpoint: config.endpoint.replace(/\/$/, ""),
    flushIntervalMs: positiveInteger(config.flushIntervalMs, DEFAULT_FLUSH_INTERVAL_MS),
    batchSize: positiveInteger(config.batchSize, DEFAULT_BATCH_SIZE),
    maxQueueSize: positiveInteger(config.maxQueueSize, DEFAULT_MAX_QUEUE_SIZE),
    storagePrefix: config.storagePrefix?.trim() || "aiops.telemetry",
  };
}

function positiveInteger(value: number | undefined, fallback: number): number {
  return Number.isInteger(value) && (value ?? 0) > 0 ? value! : fallback;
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
