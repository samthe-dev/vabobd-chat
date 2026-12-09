import type { ChatApi } from "./chat-api";
import { wsUrlFromApi } from "./chat-api";

export type ServerEvent = {
  type: string;
  payload: Record<string, unknown>;
};

export type ChatSocketHandlers = {
  onEvent: (event: ServerEvent) => void;
  onStatus: (status: "connecting" | "open" | "closed") => void;
};

// The realtime client: one connection, ticket auth, exponential backoff
// reconnect with a sync replay on every open (§7). Sends typing, read and
// delivered receipts; message sending itself goes over REST so a dropped
// socket never blocks a send.
export class ChatSocket {
  private api: ChatApi;
  private handlers: ChatSocketHandlers;
  private ws: WebSocket | null = null;
  private attempt = 0;
  private stopped = false;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private pendingTyping = new Set<string>();
  private pendingReceipts = new Map<string, number>();
  private openRetry: ReturnType<typeof setTimeout> | null = null;

  constructor(api: ChatApi, handlers: ChatSocketHandlers) {
    this.api = api;
    this.handlers = handlers;
  }

  start() {
    this.stopped = false;
    this.connect();
  }

  stop() {
    this.stopped = true;
    if (this.reconnectTimer) clearTimeout(this.reconnectTimer);
    if (this.openRetry) clearTimeout(this.openRetry);
    this.ws?.close();
    this.ws = null;
  }

  private connect() {
    if (this.stopped) return;
    this.handlers.onStatus("connecting");
    this.api
      .wsTicket()
      .then(({ ticket }) => {
        if (this.stopped) return;
        const ws = new WebSocket(`${wsUrlFromApi()}/ws?ticket=${encodeURIComponent(ticket)}`);
        this.ws = ws;
        ws.onopen = () => {
          this.attempt = 0;
          this.handlers.onStatus("open");
          this.flushPending();
        };
        ws.onmessage = (e) => {
          try {
            const env = JSON.parse(e.data as string) as { type: string; payload?: Record<string, unknown> };
            if (!env.type) return;
            this.handlers.onEvent({ type: env.type, payload: env.payload ?? {} });
          } catch {
            // malformed frame: ignore, the connection stays healthy
          }
        };
        ws.onclose = () => {
          this.ws = null;
          if (this.stopped) return;
          this.handlers.onStatus("closed");
          const delay = Math.min(15000, 1000 * 2 ** this.attempt);
          this.attempt += 1;
          this.reconnectTimer = setTimeout(() => this.connect(), delay);
        };
        ws.onerror = () => ws.close();
      })
      .catch(() => {
        if (this.stopped) return;
        this.handlers.onStatus("closed");
        const delay = Math.min(15000, 1000 * 2 ** this.attempt);
        this.attempt += 1;
        this.reconnectTimer = setTimeout(() => this.connect(), delay);
      });
  }

  get isOpen(): boolean {
    return this.ws?.readyState === WebSocket.OPEN;
  }

  send(type: string, payload: unknown) {
    if (!this.isOpen || !this.ws) return false;
    this.ws.send(
      JSON.stringify({
        type,
        id: `${Date.now()}-${Math.random().toString(16).slice(2)}`,
        payload,
      }),
    );
    return true;
  }

  // Server replays unseen messages in response to a sync map (§7).
  sync(knownSeqs: Record<string, number>) {
    this.send("sync", { conversations: knownSeqs });
  }

  // Rate-limited to one event per 3s per conversation client-side (§7);
  // the server drops excess anyway, so queueing replaces the last one.
  typing(conversationId: string) {
    this.pendingTyping.add(conversationId);
    if (this.openRetry) return;
    this.openRetry = setTimeout(() => {
      this.openRetry = null;
      this.flushPending();
    }, 3000);
  }

  read(conversationId: string, upToSeq: number) {
    this.pendingReceipts.set(`read:${conversationId}`, upToSeq);
    this.flushPending();
  }

  delivered(conversationId: string, upToSeq: number) {
    this.pendingReceipts.set(`delivered:${conversationId}`, upToSeq);
    this.flushPending();
  }

  private flushPending() {
    if (!this.isOpen) return;
    for (const id of Array.from(this.pendingTyping)) this.send("typing", { conversation_id: id });
    this.pendingTyping.clear();
    for (const [key, seq] of Array.from(this.pendingReceipts.entries())) {
      const [type, conversationId] = key.split(":");
      this.send(type, { conversation_id: conversationId, up_to_seq: seq });
    }
    this.pendingReceipts.clear();
  }
}
