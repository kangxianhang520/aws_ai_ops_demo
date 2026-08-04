import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { init, type TelemetryClient } from "@aiops/telemetry-sdk";

let clients: TelemetryClient[];

beforeEach(() => {
  clients = [];
  localStorage.clear();
  vi.stubGlobal("fetch", vi.fn());
  Object.defineProperty(navigator, "sendBeacon", { configurable: true, value: vi.fn(() => false) });
});

afterEach(() => {
  for (const client of clients) client.destroy();
  vi.unstubAllGlobals();
});

function createClient(overrides: Partial<Parameters<typeof init>[0]> = {}): TelemetryClient {
  const client = init({
    endpoint: "https://telemetry.example.test/collect",
    flushIntervalMs: 60_000,
    batchSize: 20,
    maxQueueSize: 500,
    storagePrefix: `test.telemetry.${clients.length}`,
    ...overrides,
  });
  clients.push(client);
  return client;
}

describe("telemetry SDK init", () => {
  it("keeps stable event IDs while bounding the persisted queue", () => {
    const client = createClient({ endpoint: "", maxQueueSize: 2 });
    client.track("first");
    client.track("second", { score: 42 });
    client.track("third");

    expect(client.stats()).toMatchObject({ queued: 2, sent: 0, status: "unconfigured" });
    const queue = JSON.parse(localStorage.getItem("test.telemetry.0.queue.v1") ?? "[]") as Array<{
      requestId: string; sessionId: string; type: string; attributes: Record<string, unknown>;
    }>;
    expect(queue.map((event) => event.type)).toEqual(["second", "third"]);
    expect(queue[0].attributes).toEqual({ score: 42 });
    expect(queue[0].requestId).not.toBe(queue[1].requestId);
    expect(queue[0].sessionId).toBe(queue[1].sessionId);
  });

  it("sends one schema-versioned batch and updates statistics", async () => {
    const fetchMock = vi.mocked(fetch).mockResolvedValue({ ok: true, status: 202 } as Response);
    const client = createClient();
    client.track("game_started", { renderer: "webgl" });
    client.track("game_over", { score: 9001 });

    await client.flush();

    expect(fetchMock).toHaveBeenCalledOnce();
    const [endpoint, request] = fetchMock.mock.calls[0];
    expect(endpoint).toBe("https://telemetry.example.test/collect");
    expect(request?.method).toBe("POST");
    const payload = JSON.parse(String(request?.body)) as { schemaVersion: number; events: Array<{ type: string }> };
    expect(payload.schemaVersion).toBe(1);
    expect(payload.events.map((event) => event.type)).toEqual(["game_started", "game_over"]);
    expect(client.stats()).toMatchObject({ queued: 0, sent: 2, status: "healthy", lastError: "" });
  });

  it("preserves failed events and retries them with the original request ID", async () => {
    const fetchMock = vi.mocked(fetch)
      .mockRejectedValueOnce(new Error("offline"))
      .mockResolvedValueOnce({ ok: true, status: 202 } as Response);
    const client = createClient();
    client.track("api_error", { status: 503 });
    const original = JSON.parse(localStorage.getItem("test.telemetry.0.queue.v1") ?? "[]")[0].requestId;

    await client.flush();
    expect(client.stats()).toMatchObject({ queued: 1, status: "error", lastError: "offline" });
    await client.flush();

    const retryPayload = JSON.parse(String(fetchMock.mock.calls[1][1]?.body)) as { events: Array<{ requestId: string }> };
    expect(retryPayload.events[0].requestId).toBe(original);
    expect(client.stats()).toMatchObject({ queued: 0, sent: 1, status: "healthy" });
  });

  it("flushes pending events through sendBeacon when destroyed", () => {
    const beacon = vi.fn<(url: string, data?: BodyInit) => boolean>(() => true);
    Object.defineProperty(navigator, "sendBeacon", { configurable: true, value: beacon });
    const client = createClient();
    client.track("page_closed");

    client.destroy();
    clients = [];

    expect(beacon).toHaveBeenCalledOnce();
    expect(beacon.mock.calls[0][0]).toBe("https://telemetry.example.test/collect");
    expect(client.stats()).toMatchObject({ queued: 0, sent: 2, status: "healthy" });
  });
});
