import { isMyGo } from "mygo-runtime";
import { StudioService, events, type AppSnapshot } from "../mygo";

export type { AppSnapshot };
export type BridgeMode = "mygo" | "http" | "mock";

export interface StudioBridge {
  readonly mode: BridgeMode;
  getSnapshot(): Promise<AppSnapshot>;
  ping(message: string): Promise<string>;
  onStateUpdated(handler: (snapshot: AppSnapshot) => void): () => void;
}

const httpBaseUrl = (import.meta.env.VITE_BRIDGE_HTTP_URL as string | undefined)?.replace(/\/+$/, "");

function createMockSnapshot(): AppSnapshot {
  return {
    appName: "Vibe Key Studio",
    appVersion: "0.1.0-mock",
    goVersion: "standalone-browser",
    platform: "darwin",
    arch: "arm64",
    deviceStatus: "simulated",
    activeTargetId: "antigravity",
    updatedAt: new Date().toISOString(),
  };
}

class MyGoBridge implements StudioBridge {
  readonly mode: BridgeMode = "mygo";

  getSnapshot(): Promise<AppSnapshot> {
    return StudioService.getSnapshot();
  }

  ping(message: string): Promise<string> {
    return StudioService.ping(message);
  }

  onStateUpdated(handler: (snapshot: AppSnapshot) => void): () => void {
    return events.stateUpdated.on(handler);
  }
}

class HttpBridge implements StudioBridge {
  readonly mode: BridgeMode = "http";
  private readonly baseUrl: string;

  constructor(baseUrl: string) {
    this.baseUrl = baseUrl;
  }

  async getSnapshot(): Promise<AppSnapshot> {
    const res = await fetch(`${this.baseUrl}/api/snapshot`);
    if (!res.ok) {
      throw new Error(`HTTP bridge /api/snapshot failed: ${res.status}`);
    }
    return (await res.json()) as AppSnapshot;
  }

  async ping(message: string): Promise<string> {
    const res = await fetch(`${this.baseUrl}/api/ping`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ message }),
    });
    if (!res.ok) {
      throw new Error(`HTTP bridge /api/ping failed: ${res.status}`);
    }
    const data = (await res.json()) as { reply: string };
    return data.reply;
  }

  onStateUpdated(handler: (snapshot: AppSnapshot) => void): () => void {
    const es = new EventSource(`${this.baseUrl}/api/events`);
    const listener = (ev: MessageEvent) => {
      try {
        handler(JSON.parse(ev.data) as AppSnapshot);
      } catch {
        // Ignore malformed SSE payloads in dev bridge mode.
      }
    };
    es.addEventListener("stateUpdated", listener);
    return () => {
      es.removeEventListener("stateUpdated", listener);
      es.close();
    };
  }
}

class MockBridge implements StudioBridge {
  readonly mode: BridgeMode = "mock";
  private snapshot: AppSnapshot = createMockSnapshot();
  private readonly listeners = new Set<(snapshot: AppSnapshot) => void>();

  async getSnapshot(): Promise<AppSnapshot> {
    this.snapshot = { ...this.snapshot, updatedAt: new Date().toISOString() };
    return this.snapshot;
  }

  async ping(message: string): Promise<string> {
    return message ? `pong (mock): ${message}` : "pong (mock)";
  }

  onStateUpdated(handler: (snapshot: AppSnapshot) => void): () => void {
    this.listeners.add(handler);
    return () => {
      this.listeners.delete(handler);
    };
  }
}

export function createStudioBridge(): StudioBridge {
  if (isMyGo()) {
    return new MyGoBridge();
  }
  if (httpBaseUrl) {
    return new HttpBridge(httpBaseUrl);
  }
  return new MockBridge();
}

export const studioBridge: StudioBridge = createStudioBridge();
