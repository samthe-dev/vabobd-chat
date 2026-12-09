import { apiRequest, ApiError } from "./api";

const API_URL = process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8567";

export type Conversation = {
  id: string;
  status: "pending" | "accepted" | "declined";
  initiator_id: string;
  last_seq: number;
  created_at: string;
  other_user_id: string;
  other_name?: string;
  other_avatar_version?: number | null;
  other_read_seq?: number;
  other_delivered_seq?: number;
  last_body?: string;
  last_at?: string;
  last_sender_id?: string;
  last_deleted?: boolean;
};

export type Attachment = {
  id: string;
  mime?: string;
  url?: string;
  thumb_url?: string;
};

export type Message = {
  id: string;
  conversation_id: string;
  sender_id: string;
  seq: number;
  client_msg_id: string;
  body: string | null;
  created_at: string;
  deleted?: boolean;
  attachments?: Attachment[];
};

export type PublicUser = {
  user_id: string;
  username: string;
  display_name: string;
};

type GetToken = () => Promise<string | null>;

// Same 401-refresh-retry contract as authFetch, but for POST/DELETE bodies.
async function authed<T>(
  getToken: GetToken,
  path: string,
  opts: { method?: string; body?: unknown } = {},
): Promise<T> {
  const token = await getToken();
  if (!token) throw new ApiError(401, "unauthorized");
  try {
    return await apiRequest<T>(path, { ...opts, token });
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      const next = await getToken();
      if (!next) throw err;
      return await apiRequest<T>(path, { ...opts, token: next });
    }
    throw err;
  }
}

export type ChatApi = {
  listConversations(): Promise<{ conversations: Conversation[] }>;
  createConversation(otherUserId: string): Promise<{ conversation: Conversation; created: boolean }>;
  acceptConversation(id: string): Promise<{ status: string }>;
  declineConversation(id: string): Promise<{ status: string }>;
  listMessages(id: string, afterSeq?: number, limit?: number): Promise<{ messages: Message[] }>;
  sendMessage(
    id: string,
    clientMsgId: string,
    body: string,
  ): Promise<{ message: Message; duplicate: boolean }>;
  searchUser(username: string): Promise<PublicUser>;
  avatarUrl(userId: string): Promise<{ url: string; version: number }>;
  blockUser(blockedUserId: string): Promise<{ message: string }>;
  reportUser(body: { reported_user_id: string; reason: string; message_id?: string }): Promise<{ message: string }>;
  wsTicket(): Promise<{ ticket: string }>;
  resendVerification(): Promise<{ message: string }>;
};

export function makeChatApi(getToken: GetToken): ChatApi {
  return {
    listConversations: () => authed(getToken, "/v1/conversations"),
    createConversation: (otherUserId) =>
      authed(getToken, "/v1/conversations", { method: "POST", body: { other_user_id: otherUserId } }),
    acceptConversation: (id) => authed(getToken, `/v1/conversations/${id}/accept`, { method: "POST" }),
    declineConversation: (id) => authed(getToken, `/v1/conversations/${id}/decline`, { method: "POST" }),
    listMessages: (id, afterSeq = 0, limit = 100) =>
      authed(
        getToken,
        `/v1/conversations/${id}/messages?after_seq=${afterSeq}&limit=${limit}`,
      ),
    sendMessage: (id, clientMsgId, body) =>
      authed(getToken, `/v1/conversations/${id}/messages`, {
        method: "POST",
        body: { client_msg_id: clientMsgId, body },
      }),
    searchUser: (username) =>
      authed(
        getToken,
        `/v1/users/search?username=${encodeURIComponent(username)}`,
      ),
    avatarUrl: (userId) => authed(getToken, `/v1/users/${userId}/avatar`),
    blockUser: (blockedUserId) =>
      authed(getToken, "/v1/blocks", { method: "POST", body: { blocked_user_id: blockedUserId } }),
    reportUser: (body) =>
      authed(getToken, "/v1/reports", { method: "POST", body }),
    wsTicket: () => authed(getToken, "/v1/ws-ticket", { method: "POST" }),
    resendVerification: () =>
      authed(getToken, "/v1/auth/resend-verification", { method: "POST" }),
  };
}

// ---- client-side state (last-read markers and the user directory) ----
// The conversation list endpoint does not carry display names or read
// counters, so the client keeps both: profiles are cached whenever a
// search or a message reveals them, and unread counts come from the
// last-read marker tracked against the server's last_seq.

export type PersistedState = {
  readSeqs: Record<string, number>;
  directory: Record<string, { display_name: string; username: string }>;
};

const STORAGE_KEY = "vabobd.chat.state.v1";

export function loadState(): PersistedState {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (raw) return JSON.parse(raw) as PersistedState;
  } catch {
    // corrupted or unavailable storage: start fresh
  }
  return { readSeqs: {}, directory: {} };
}

export function saveState(state: PersistedState) {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(state));
  } catch {
    // storage full or blocked: the session keeps working in memory
  }
}

export function newClientMsgId(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) {
    return crypto.randomUUID();
  }
  return `${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

export function wsUrlFromApi(): string {
  return API_URL.replace(/^http/, "ws");
}
