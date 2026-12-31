import type { ConnectionState, ServerMessage } from "./types";

const DEFAULT_WS_URL = "ws://localhost:8080/ws/view";
const BACKOFF_SCHEDULE_MS = [1000, 2000, 5000, 15000];

export interface HubClientOptions {
  url?: string;
  onMessage: (message: ServerMessage) => void;
  onStateChange: (state: ConnectionState) => void;
}

function isServerMessage(value: unknown): value is ServerMessage {
  if (typeof value !== "object" || value === null) {
    return false;
  }
  const record = value as Record<string, unknown>;
  if (record.type === "snapshot") {
    return Array.isArray(record.agents);
  }
  if (record.type === "agent_upsert") {
    return typeof record.agent === "object" && record.agent !== null;
  }
  if (record.type === "agent_remove") {
    return typeof record.agent_id === "string";
  }
  return false;
}

export class HubClient {
  private readonly url: string;
  private readonly onMessage: (message: ServerMessage) => void;
  private readonly onStateChange: (state: ConnectionState) => void;

  private socket: WebSocket | null = null;
  private reconnectTimer: number | null = null;
  private attempt = 0;
  private stopped = false;

  constructor(options: HubClientOptions) {
    const envUrl = import.meta.env.VITE_WS_URL?.trim();
    this.url = options.url || envUrl || DEFAULT_WS_URL;
    this.onMessage = options.onMessage;
    this.onStateChange = options.onStateChange;
  }

  start(): void {
    this.stopped = false;
    this.connect(false);
  }

  stop(): void {
    this.stopped = true;
    if (this.reconnectTimer !== null) {
      window.clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    if (this.socket) {
      this.socket.close();
      this.socket = null;
    }
  }

  private connect(isReconnect: boolean): void {
    if (this.stopped) {
      return;
    }

    this.onStateChange(isReconnect ? "reconnecting" : "connecting");

    let ws: WebSocket;
    try {
      ws = new WebSocket(this.url);
    } catch {
      this.scheduleReconnect();
      return;
    }

    this.socket = ws;

    ws.addEventListener("open", () => {
      if (this.socket !== ws) {
        return;
      }
      this.attempt = 0;
      this.onStateChange("connected");
    });

    ws.addEventListener("message", (event) => {
      if (this.socket !== ws || typeof event.data !== "string") {
        return;
      }
      try {
        const parsed: unknown = JSON.parse(event.data);
        if (isServerMessage(parsed)) {
          this.onMessage(parsed);
        }
      } catch {
        // Ignore malformed server payloads
      }
    });

    ws.addEventListener("close", () => {
      if (this.socket !== ws) {
        return;
      }
      this.socket = null;
      if (!this.stopped) {
        this.scheduleReconnect();
      }
    });

    ws.addEventListener("error", () => {
      // Browser fires close immediately after error; close handler schedules reconnect.
      if (this.socket === ws && ws.readyState === WebSocket.OPEN) {
        ws.close();
      }
    });
  }

  private scheduleReconnect(): void {
    if (this.stopped || this.reconnectTimer !== null) {
      return;
    }
    this.onStateChange("reconnecting");
    const idx = Math.min(this.attempt, BACKOFF_SCHEDULE_MS.length - 1);
    const delayMs = BACKOFF_SCHEDULE_MS[idx];
    this.attempt += 1;

    this.reconnectTimer = window.setTimeout(() => {
      this.reconnectTimer = null;
      this.connect(true);
    }, delayMs);
  }
}
