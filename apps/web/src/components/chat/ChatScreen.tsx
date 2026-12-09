"use client";

import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useRouter } from "next/navigation";
import { useAuth } from "@/lib/auth-context";
import {
  makeChatApi,
  loadState,
  saveState,
  newClientMsgId,
  type Conversation,
  type Message,
  type PersistedState,
  type PublicUser,
} from "@/lib/chat-api";
import { ChatSocket, type ServerEvent } from "@/lib/chat-ws";

type MsgState = "sending" | "failed";
type ChatMessage = Message & { state?: MsgState };

type ConvExtra = {
  status?: "connecting" | "open" | "closed";
  loading?: boolean;
  error?: string | null;
};

const TYPING_TTL = 5000;

// Presigned avatar URLs are cached per (user, version); refetched when the
// version changes (new upload) or the URL nears its 1h expiry.
const AVATAR_TTL_MS = 45 * 60 * 1000;
type AvatarCacheEntry = { version: number; url: string; at: number };
const avatarCache = new Map<string, AvatarCacheEntry>();

type AvatarProps = {
  userId: string;
  name: string;
  avatarVersion?: number | null;
  loadAvatarUrl: (userId: string) => Promise<{ url: string }>;
};

// Monochrome initials avatar per the Editorial Taste design; no per-user hues.
function Avatar({ userId, name, avatarVersion, loadAvatarUrl }: AvatarProps) {
  const [url, setUrl] = useState<string | null>(() => {
    if (!avatarVersion) return null;
    const cached = avatarCache.get(userId);
    return cached && cached.version === avatarVersion ? cached.url : null;
  });

  useEffect(() => {
    if (!avatarVersion) {
      setUrl(null);
      return;
    }
    const cached = avatarCache.get(userId);
    if (cached && cached.version === avatarVersion && Date.now() - cached.at < AVATAR_TTL_MS) {
      setUrl(cached.url);
      return;
    }
    let cancelled = false;
    void loadAvatarUrl(userId)
      .then((res) => {
        avatarCache.set(userId, { version: avatarVersion, url: res.url, at: Date.now() });
        if (!cancelled) setUrl(res.url);
      })
      .catch(() => {
        // presign failed (or user has no avatar): keep the initials fallback
      });
    return () => {
      cancelled = true;
    };
  }, [userId, avatarVersion, loadAvatarUrl]);

  const initials =
    name
      .trim()
      .split(/\s+/)
      .slice(0, 2)
      .map((w) => w.charAt(0).toUpperCase())
      .join("") || "?";
  return (
    <span className="conv-avatar" aria-hidden="true">
      {url ? <img src={url} alt="" /> : initials}
    </span>
  );
}

function timeOf(iso: string): string {
  return new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

function dayOf(iso: string): string {
  return new Date(iso).toLocaleDateString([], {
    weekday: "long",
    day: "numeric",
    month: "long",
  });
}

function relativeLastSeen(iso: string): string {
  const mins = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 60000));
  if (mins < 60) return `last seen ${mins} min ago`;
  const hours = Math.round(mins / 60);
  if (hours < 24) return `last seen ${hours} h ago`;
  return `last seen ${new Date(iso).toLocaleDateString()}`;
}

// WhatsApp-style receipt ticks: one tick for sent, two for delivered, two for read.
function ReceiptTicks({ kind }: { kind: string }) {
  if (kind === "sent") {
    return (
      <svg viewBox="0 0 16 12" width="14" height="10" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-label="sent">
        <path d="m2 6.5 3 3L11 2.5" />
      </svg>
    );
  }
  return (
    <svg viewBox="0 0 22 12" width="18" height="10" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-label={kind === "read" ? "read" : "delivered"}>
      <path d="m2 7 3 3L10 3.5" />
      <path d="m11 7 3 3L19 3.5" />
    </svg>
  );
}

export default function ChatScreen() {
  const { user, refresh, logout } = useAuth();
  const router = useRouter();

  const api = useMemo(() => makeChatApi(refresh), [refresh]);
  const stateRef = useRef<PersistedState>(loadState());
  const [state, setState] = useState<PersistedState>(stateRef.current);
  const [convs, setConvs] = useState<Conversation[]>([]);
  const [convExtras, setConvExtras] = useState<Record<string, ConvExtra>>({});
  const [messages, setMessages] = useState<Record<string, ChatMessage[]>>({});
  const [activeId, setActiveId] = useState<string | null>(null);
  const [receipts, setReceipts] = useState<Record<string, { delivered: number; read: number }>>({});
  const [presence, setPresence] = useState<Record<string, { online: boolean; lastSeenAt?: string }>>({});
  const [typingUntil, setTypingUntil] = useState<Record<string, number>>({});
  const [socketStatus, setSocketStatus] = useState<"connecting" | "open" | "closed">("connecting");
  const [railStatus, setRailStatus] = useState<"loading" | "ready" | "error">("loading");
  const [search, setSearch] = useState("");
  const [searchResult, setSearchResult] = useState<PublicUser | null>(null);
  const [searchError, setSearchError] = useState<string | null>(null);
  const [searchBusy, setSearchBusy] = useState(false);
  const [reportOpen, setReportOpen] = useState(false);
  const [blockOpen, setBlockOpen] = useState(false);
  const [reportReason, setReportReason] = useState("");
  const [draft, setDraft] = useState("");
  const [sendBusy, setSendBusy] = useState(false);
  const [msgMenu, setMsgMenu] = useState<{ msg: ChatMessage; deletableEveryone: boolean } | null>(null);

  const pressTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const clearPress = useCallback(() => {
    if (pressTimer.current) {
      clearTimeout(pressTimer.current);
      pressTimer.current = null;
    }
  }, []);

  const socketRef = useRef<ChatSocket | null>(null);
  const activeIdRef = useRef<string | null>(null);
  const convsRef = useRef<Conversation[]>([]);
  const listRef = useRef<HTMLDivElement>(null);
  convsRef.current = convs;
  activeIdRef.current = activeId;

  const patchState = useCallback((patch: Partial<PersistedState>) => {
    stateRef.current = { ...stateRef.current, ...patch };
    saveState(stateRef.current);
    setState(stateRef.current);
  }, []);

  // ---- persistence helpers ----

  const rememberUser = useCallback(
    (userId: string, profile: { display_name: string; username: string }) => {
      const dir = { ...stateRef.current.directory, [userId]: profile };
      patchState({ directory: dir });
    },
    [patchState],
  );

  // Conversations carry the other member's read counters; seed receipts from
  // them so sent/delivered/read is correct right after a reload (§6).
  const applyReceiptsFromConvs = useCallback((list: Conversation[]) => {
    setReceipts((prev) => {
      const next = { ...prev };
      for (const c of list) {
        const delivered = c.other_delivered_seq ?? 0;
        const read = c.other_read_seq ?? 0;
        if (!delivered && !read) continue;
        const cur = next[c.id] ?? { delivered: 0, read: 0 };
        next[c.id] = {
          delivered: Math.max(cur.delivered, delivered),
          read: Math.max(cur.read, read),
        };
      }
      return next;
    });
  }, []);

  const markRead = useCallback(
    (convId: string, seq: number) => {
      if ((stateRef.current.readSeqs[convId] ?? 0) >= seq) return;
      patchState({ readSeqs: { ...stateRef.current.readSeqs, [convId]: seq } });
      socketRef.current?.read(convId, seq);
    },
    [patchState],
  );

  // ---- realtime events ----

  const handleEvent = useCallback(
    (event: ServerEvent) => {
      const p = event.payload;
      switch (event.type) {
        case "message.new": {
          const msg = p.message as Message | undefined;
          const conv = p.conversation as Conversation | undefined;
          if (!msg) return;
          if (conv) {
            const exists = convsRef.current.some((c) => c.id === conv.id);
            if (exists) {
              setConvs((prev) => prev.map((c) => (c.id === conv.id ? { ...c, last_seq: Math.max(c.last_seq, msg.seq) } : c)));
            } else {
              // A brand-new request arrives without the other side's
              // profile; the list endpoint carries it, so refresh.
              void loadConversations();
            }
          }
          setMessages((prev) => {
            const list = prev[msg.conversation_id] ?? [];
            const withoutPending = list.filter(
              (m) => !(m.client_msg_id && m.client_msg_id === msg.client_msg_id && m.state),
            );
            const known = withoutPending.some((m) => m.id === msg.id);
            const next = known
              ? withoutPending.map((m) => (m.id === msg.id ? msg : m))
              : [...withoutPending, msg];
            return { ...prev, [msg.conversation_id]: sortMessages(next) };
          });
          // Reading happens only while the thread is open and visible (§6).
          const open = activeIdRef.current === msg.conversation_id;
          if (open && document.visibilityState === "visible") {
            markRead(msg.conversation_id, msg.seq);
          }
          break;
        }
        case "message.ack": {
          const { id, seq, created_at, request_id } = p as {
            id: string; seq: number; created_at: string; request_id?: string;
          };
          if (request_id) resolveOptimistic(request_id, { id, seq, created_at });
          break;
        }
        case "message.deleted": {
          const msgId = p.id as string;
          const convId = p.conversation_id as string | undefined;
          setMessages((prev) => {
            const target = convId
              ? { [convId]: prev[convId] }
              : Object.fromEntries(Object.entries(prev).filter(([, list]) => list.some((m) => m.id === msgId)));
            const updated = { ...prev };
            for (const key of Object.keys(target)) {
              updated[key] = (prev[key] ?? []).map((m) =>
                m.id === msgId ? { ...m, deleted: true, body: null, attachments: undefined } : m,
              );
            }
            return updated;
          });
          break;
        }
        case "receipt.delivered":
        case "receipt.read": {
          const { conversation_id, up_to_seq } = p as { conversation_id: string; up_to_seq: number };
          setReceipts((prev) => {
            const cur = prev[conversation_id] ?? { delivered: 0, read: 0 };
            return {
              ...prev,
              [conversation_id]: {
                delivered:
                  event.type === "receipt.delivered" ? Math.max(cur.delivered, up_to_seq) : cur.delivered,
                read: event.type === "receipt.read" ? Math.max(cur.read, up_to_seq) : cur.read,
              },
            };
          });
          break;
        }
        case "typing": {
          const { conversation_id } = p as { conversation_id: string };
          setTypingUntil((prev) => ({ ...prev, [conversation_id]: Date.now() + TYPING_TTL }));
          break;
        }
        case "presence": {
          const { user_id, online, last_seen_at } = p as {
            user_id: string; online: boolean; last_seen_at?: string;
          };
          setPresence((prev) => ({ ...prev, [user_id]: { online, lastSeenAt: last_seen_at } }));
          break;
        }
        case "conversation.updated": {
          const { conversation_id, status } = p as { conversation_id: string; status: Conversation["status"] };
          setConvs((prev) =>
            prev.map((c) => (c.id === conversation_id ? { ...c, status } : c)),
          );
          if (activeIdRef.current === conversation_id && status === "accepted") {
            void loadMessages(conversation_id, true);
          }
          break;
        }
        case "sync.result": {
          const { conversations, messages: synced } = p as {
            conversations: Conversation[];
            messages: Message[];
          };
          if (Array.isArray(conversations)) {
            setConvs((prev) => mergeConversations(prev, conversations));
            applyReceiptsFromConvs(conversations);
          }
          if (Array.isArray(synced)) {
            setMessages((prev) => {
              const next = { ...prev };
              for (const m of synced) {
                const list = next[m.conversation_id] ?? [];
                if (!list.some((x) => x.id === m.id)) {
                  next[m.conversation_id] = sortMessages([...list, m]);
                }
              }
              return next;
            });
          }
          break;
        }
        case "error": {
          const { ref } = p as { ref?: string };
          if (ref) resolveOptimistic(ref, null);
          break;
        }
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [markRead],
  );

  // Optimistic send bookkeeping: an ack or an error event settles the row.
  const resolveOptimistic = useCallback(
    (clientMsgId: string, server: { id: string; seq: number; created_at: string } | null) => {
      setMessages((prev) => {
        const convId = Object.keys(prev).find((id) =>
          (prev[id] ?? []).some((m) => m.client_msg_id === clientMsgId && m.state),
        );
        if (!convId) return prev;
        const list = prev[convId];
        let next: ChatMessage[];
        if (server) {
          next = list.map((m) =>
            m.client_msg_id === clientMsgId && m.state
              ? { ...m, id: server.id, seq: server.seq, created_at: server.created_at, state: undefined }
              : m,
          );
        } else {
          next = list.map((m) =>
            m.client_msg_id === clientMsgId && m.state ? { ...m, state: "failed" } : m,
          );
        }
        return { ...prev, [convId]: sortMessages(next) };
      });
    },
    [],
  );

  // ---- data loading ----

  const loadConversations = useCallback(async () => {
    setRailStatus("loading");
    try {
      const { conversations } = await api.listConversations();
      setConvs(conversations);
      applyReceiptsFromConvs(conversations);
      setRailStatus("ready");
    } catch (err) {
      setRailStatus("error");
      setConvExtras((prev) => ({
        ...prev,
        __rail: { error: err instanceof Error ? err.message : "Something broke" },
      }));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const loadMessages = useCallback(async (convId: string, force = false) => {
    setConvExtras((prev) => ({ ...prev, [convId]: { ...prev[convId], loading: true, error: null } }));
    try {
      const { messages: msgs } = await api.listMessages(convId);
      setMessages((prev) => {
        if (force || !(prev[convId] ?? []).some((m) => !m.state)) {
          return { ...prev, [convId]: sortMessages(msgs) };
        }
        const known = new Set(prev[convId].map((m) => m.id));
        const fresh = msgs.filter((m) => !known.has(m.id));
        return { ...prev, [convId]: sortMessages([...prev[convId], ...fresh]) };
      });
      setConvExtras((prev) => ({ ...prev, [convId]: { ...prev[convId], loading: false, error: null } }));
    } catch (err) {
      setConvExtras((prev) => ({
        ...prev,
        [convId]: { ...prev[convId], loading: false, error: err instanceof Error ? err.message : "not_loaded" },
      }));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    void loadConversations();
  }, [loadConversations]);

  // ---- socket lifecycle ----

  useEffect(() => {
    if (!user?.email_verified) return;
    const socket = new ChatSocket(api, {
      onEvent: handleEvent,
      onStatus: (status) => {
        setSocketStatus(status);
        if (status === "open") {
          const known: Record<string, number> = {};
          for (const c of convsRef.current) known[c.id] = c.last_seq;
          socket.sync(known);
        }
      },
    });
    socketRef.current = socket;
    socket.start();
    return () => {
      socket.stop();
      socketRef.current = null;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [user?.email_verified, handleEvent]);

  // ---- open a thread ----

  const openConversation = useCallback(
    (convId: string) => {
      setActiveId(convId);
      setDraft("");
      void loadMessages(convId);
      const lastSeq = convs.find((c) => c.id === convId)?.last_seq ?? 0;
      if (lastSeq > 0) markRead(convId, lastSeq);
    },
    [convs, loadMessages, markRead],
  );

  // Mark the open thread read again when it gains fresh messages and when
  // the tab becomes visible. Optimistic rows carry a placeholder seq, so
  // only settled server messages advance the read marker.
  useEffect(() => {
    if (!activeId || document.visibilityState !== "visible") return;
    const list = messages[activeId];
    const lastSeq =
      list?.reduce((max, m) => (m.state ? max : m.seq > max ? m.seq : max), 0) ?? 0;
    if (lastSeq > 0) markRead(activeId, lastSeq);
  }, [activeId, messages, markRead]);

  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState !== "visible" || !activeIdRef.current) return;
      const lastSeq = convs.find((c) => c.id === activeIdRef.current)?.last_seq ?? 0;
      if (lastSeq > 0) markRead(activeIdRef.current, lastSeq);
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, [convs, markRead]);

  // Keep the message list pinned to the bottom.
  useEffect(() => {
    const el = listRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [messages, activeId]);

  // ---- sending ----

  const send = useCallback(async () => {
    if (!activeId || !draft.trim() || sendBusy) return;
    const convId = activeId;
    const clientMsgId = newClientMsgId();
    const optimistic: ChatMessage = {
      id: clientMsgId,
      conversation_id: convId,
      sender_id: user!.user_id,
      seq: Number.MAX_SAFE_INTEGER,
      client_msg_id: clientMsgId,
      body: draft.trim(),
      created_at: new Date().toISOString(),
      state: "sending",
    };
    setMessages((prev) => ({
      ...prev,
      [convId]: sortMessages([...(prev[convId] ?? []), optimistic]),
    }));
    setDraft("");
    setSendBusy(true);
    try {
      const { message } = await api.sendMessage(convId, clientMsgId, optimistic.body!);
      setMessages((prev) => {
        const list = prev[convId] ?? [];
        const next = list.map((m) =>
          m.client_msg_id === clientMsgId && m.state ? message : m,
        );
        return { ...prev, [convId]: sortMessages(next) };
      });
      setConvs((prev) => prev.map((c) => (c.id === convId ? { ...c, last_seq: message.seq } : c)));
      markRead(convId, message.seq);
    } catch {
      resolveOptimistic(clientMsgId, null);
    } finally {
      setSendBusy(false);
    }
  }, [activeId, draft, sendBusy, api, user, markRead, resolveOptimistic]);

  const retry = useCallback(
    async (clientMsgId: string) => {
      if (!activeId) return;
      const list = messages[activeId] ?? [];
      const msg = list.find((m) => m.client_msg_id === clientMsgId);
      if (!msg?.body) return;
      setMessages((prev) => ({
        ...prev,
        [activeId]: (prev[activeId] ?? []).map((m) =>
          m.client_msg_id === clientMsgId ? { ...m, state: "sending" } : m,
        ),
      }));
      try {
        await api.sendMessage(activeId, clientMsgId, msg.body);
      } catch {
        resolveOptimistic(clientMsgId, null);
      }
    },
    [activeId, messages, api, resolveOptimistic],
  );

  const deleteMessage = useCallback(
    (msg: ChatMessage, scope: "me" | "everyone") => {
      if (!socketRef.current?.isOpen) return;
      socketRef.current.send("message.delete", { message_id: msg.id, scope });
      if (scope === "me") {
        setMessages((prev) => ({
          ...prev,
          [msg.conversation_id]: (prev[msg.conversation_id] ?? []).filter((m) => m.id !== msg.id),
        }));
      }
    },
    [],
  );

  const sendTyping = useCallback(() => {
    if (activeId) socketRef.current?.typing(activeId);
  }, [activeId]);

  // ---- starting a chat ----

  const runSearch = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault();
      const username = search.trim().replace(/^@/, "");
      if (!username || searchBusy) return;
      setSearchBusy(true);
      setSearchError(null);
      setSearchResult(null);
      try {
        const result = await api.searchUser(username);
        setSearchResult(result);
        rememberUser(result.user_id, { display_name: result.display_name, username: result.username });
      } catch (err) {
        const code = err instanceof Error ? err.message : "not_found";
        setSearchError(
          code === "email_not_verified"
            ? "Verify your email first to find people."
            : code === "rate_limited"
              ? "Too many searches; try again in a minute."
              : "No user with that username.",
        );
      } finally {
        setSearchBusy(false);
      }
    },
    [search, searchBusy, api, rememberUser],
  );

  const startWith = useCallback(
    async (target: PublicUser) => {
      setSearchBusy(true);
      try {
        const { conversation } = await api.createConversation(target.user_id);
        // The create response carries no other_user_id; the list endpoint
        // fills it, so refresh the rail and open with the real record.
        const { conversations } = await api.listConversations();
        setConvs(conversations);
        setSearchResult(null);
        setSearch("");
        openConversation(conversation.id);
      } catch {
        setSearchError("Could not start the conversation.");
      } finally {
        setSearchBusy(false);
      }
    },
    [api, openConversation],
  );

  const respondToRequest = useCallback(
    async (convId: string, accept: boolean) => {
      try {
        if (accept) await api.acceptConversation(convId);
        else await api.declineConversation(convId);
        setConvs((prev) =>
          accept
            ? prev.map((c) => (c.id === convId ? { ...c, status: "accepted" } : c))
            : prev.filter((c) => c.id !== convId),
        );
        if (activeIdRef.current === convId && !accept) setActiveId(null);
      } catch {
        setConvExtras((prev) => ({
          ...prev,
          [convId]: { ...prev[convId], error: "Could not update the request." },
        }));
      }
      // eslint-disable-next-line react-hooks/exhaustive-deps
    },
    [api],
  );

  const blockUser = useCallback(
    async (otherId: string) => {
      try {
        await api.blockUser(otherId);
        setConvs((prev) => prev.filter((c) => c.other_user_id !== otherId));
        setBlockOpen(false);
        if (activeIdRef.current) setActiveId(null);
      } catch {
        // block endpoint is rate limited; a failure keeps the thread usable
      }
    },
    [api],
  );

  const reportUser = useCallback(
    async (otherId: string, reason: string) => {
      try {
        await api.reportUser({ reported_user_id: otherId, reason });
        setReportOpen(false);
        setReportReason("");
      } catch {
        // report endpoint is rate limited; a failure keeps the form open
      }
    },
    [api],
  );

  // ---- typing indicator tick ----

  const [, forceTick] = useState(0);
  useEffect(() => {
    if (!Object.values(typingUntil).some((t) => t > Date.now())) return;
    const timer = setInterval(() => forceTick((n) => n + 1), 1000);
    return () => clearInterval(timer);
  }, [typingUntil]);

  // ---- derived ----

  const verified = user!.email_verified;

  const nameOf = useCallback(
    (userId: string, fallback?: string): string =>
      stateRef.current.directory[userId]?.display_name ?? fallback ?? "New contact",
    [],
  );


  const active = convs.find((c) => c.id === activeId) ?? null;

  const unreadOf = useCallback(
    (conv: Conversation): number => {
      const read = stateRef.current.readSeqs[conv.id] ?? 0;
      return Math.max(0, conv.last_seq - read);
    },
    [],
  );

  const canSend = useMemo(() => {
    if (!active || !verified) return { ok: false, why: "" };
    if (active.status === "accepted") return { ok: true, why: "" };
    if (active.status === "declined") {
      return active.initiator_id === user!.user_id
        ? { ok: false, why: "Your request was declined." }
        : { ok: false, why: "You declined this request." };
    }
    // pending
    if (active.initiator_id !== user!.user_id) {
      return { ok: false, why: "Accept the request to reply." };
    }
    const sent = (messages[active.id] ?? []).some((m) => m.sender_id === user!.user_id);
    if (sent) return { ok: false, why: "Waiting for a reply. Sending stays locked until they accept." };
    return { ok: true, why: "" };
  }, [active, verified, messages, user]);

  const activeMessages = active ? messages[active.id] ?? [] : [];
  const otherId = active?.other_user_id ?? null;
  const activeTyping = active ? (typingUntil[active.id] ?? 0) > Date.now() : false;
  const activePresence = otherId ? presence[otherId] : undefined;

  // ---- render ----

  return (
    <main className="chat-shell">
      <header className="topbar">
        <a className="wordmark" href="/">vabobd chat</a>
        <div className="topbar-me">
          <Avatar userId={user!.user_id} name={user!.display_name} avatarVersion={user!.avatar_version} loadAvatarUrl={api.avatarUrl} />
          <a className="quiet-link" href="/settings">Settings</a>
          <button type="button" className="quiet-link" onClick={() => void logout().then(() => router.replace("/login"))}>
            Log out
          </button>
        </div>
      </header>

      <div className={`chat-layout${activeId ? " thread-open" : ""}`}>
        <nav className="rail" aria-label="Conversations">
          <div className="rail-head">
            <h2 className="rail-title">
              Chats
              <span className="rail-actions">
                <a className="quiet-link" href="/settings">Settings</a>
                <button type="button" className="quiet-link" onClick={() => void logout().then(() => router.replace("/login"))}>
                  Log out
                </button>
              </span>
            </h2>
            {verified ? (
              <form className="search-field" onSubmit={runSearch}>
                <label className="visually-hidden" htmlFor="username-search">Find a friend by username</label>
                <input
                  id="username-search"
                  type="text"
                  placeholder="Search or start a new chat"
                  autoComplete="off"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                />
                <button type="submit" className="search-btn" aria-label="Search" disabled={searchBusy || !search.trim()}>
                  <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
                    <circle cx="11" cy="11" r="7" />
                    <path d="m20 20-3.5-3.5" />
                  </svg>
                </button>
              </form>
            ) : null}
          </div>

          {searchResult ? (
            <div className="search-result">
              <span className="sr-name">{searchResult.display_name}</span>
              <span className="sr-handle">@{searchResult.username}</span>
              <div className="btn-row">
                <button type="button" className="btn" disabled={searchBusy} onClick={() => void startWith(searchResult)}>
                  Start conversation
                </button>
              </div>
            </div>
          ) : null}
          {searchError ? <div className="search-result"><p className="sr-error">{searchError}</p></div> : null}

          <div className="rail-list">
            {!verified ? (
              <div className="rail-note">
                <p>
                  Your email is not verified, so search and sending stay locked.
                  Check your inbox for the verification link.
                </p>
                <button
                  type="button"
                  className="quiet-link"
                  onClick={() => void api.resendVerification()}
                >
                  Resend the link
                </button>
              </div>
            ) : null}

            {railStatus === "loading" ? (
              <div aria-hidden="true">
                <div className="skeleton-row"><div className="conv-skeleton" /></div>
                <div className="skeleton-row"><div className="conv-skeleton" /></div>
                <div className="skeleton-row"><div className="conv-skeleton" /></div>
              </div>
            ) : null}

            {railStatus === "error" ? (
              <div className="rail-note">
                <p>The conversation list could not load.</p>
                <button type="button" className="quiet-link" onClick={() => void loadConversations()}>
                  Try again
                </button>
              </div>
            ) : null}

            {railStatus === "ready" && convs.length === 0 && verified ? (
              <div className="rail-note">
                <p><strong>No conversations yet.</strong></p>
                <p>Find a friend by their username above, and your first message becomes a request they accept.</p>
              </div>
            ) : null}

            {convs.map((conv) => {
              const list = messages[conv.id] ?? [];
              const last = list[list.length - 1];
              const unread = unreadOf(conv);
              const pendingIn = conv.status === "pending" && conv.initiator_id !== user!.user_id;
              const pendingOut = conv.status === "pending" && conv.initiator_id === user!.user_id;
              const previewBody = last
                ? last.deleted
                  ? "Message deleted"
                  : last.body ?? "Photo"
                : conv.last_deleted
                  ? "Message deleted"
                  : conv.last_body ?? "";
              return (
                <button
                  type="button"
                  key={conv.id}
                  className={`conv-row${conv.id === activeId ? " is-selected" : ""}${unread > 0 ? " has-unread" : ""}`}
                  onClick={() => openConversation(conv.id)}
                >
                  <Avatar userId={conv.other_user_id} name={nameOf(conv.other_user_id, conv.other_name)} avatarVersion={conv.other_avatar_version} loadAvatarUrl={api.avatarUrl} />
                  <span className="conv-main">
                    <span className="conv-name">{nameOf(conv.other_user_id, conv.other_name)}</span>
                    <span className="conv-preview">
                      {pendingIn
                        ? "Message request"
                        : pendingOut
                          ? "Awaiting reply"
                          : previewBody &&
                              (conv.last_sender_id === user!.user_id || last?.sender_id === user!.user_id)
                            ? `You: ${previewBody}`
                            : previewBody}
                    </span>
                  </span>
                  <span className="conv-side">
                    <span className="conv-time">{timeOf(last?.created_at ?? conv.last_at ?? conv.created_at)}</span>
                    {unread > 0 ? <span className="unread-badge">{unread}</span> : null}
                  </span>
                  {pendingIn ? (
                    <span className="conv-actions">
                      <button
                        type="button"
                        className="quiet-link"
                        onClick={(e) => { e.stopPropagation(); void respondToRequest(conv.id, true); }}
                      >
                        Accept
                      </button>
                      <button
                        type="button"
                        className="quiet-link"
                        onClick={(e) => { e.stopPropagation(); void respondToRequest(conv.id, false); }}
                      >
                        Decline
                      </button>
                    </span>
                  ) : null}
                </button>
              );
            })}
          </div>

          {verified ? (
            <button
              type="button"
              className="wa-fab"
              aria-label="Start a new chat"
              onClick={() =>
                (document.getElementById("username-search") as HTMLInputElement | null)?.focus()
              }
            >
              <svg viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M21 11.5a8.5 8.5 0 0 1-8.5 8.5c-1.55 0-3-.42-4.25-1.15L3 20l1.15-5.25A8.5 8.5 0 1 1 21 11.5z" />
                <path d="M12 8.5v6M9 11.5h6" />
              </svg>
            </button>
          ) : null}
        </nav>

        <section className="thread" aria-label={active ? `Chat with ${nameOf(active.other_user_id)}` : "Chat"}>
          {active ? (
            <>
              <header className="thread-head">
                <button type="button" className="back-link" onClick={() => setActiveId(null)} aria-label="Back">
                  <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="m15 18-6-6 6-6" />
                  </svg>
                </button>
                <h2 className="thread-name">{nameOf(otherId!, active.other_name)}</h2>
                {active.status === "accepted" ? (
                  <span className="thread-presence">
                    {activeTyping ? (
                      "typing…"
                    ) : activePresence ? (
                      activePresence.online ? (
                        <>
                          <span className="presence-dot" aria-hidden="true" /> online
                        </>
                      ) : activePresence.lastSeenAt ? (
                        relativeLastSeen(activePresence.lastSeenAt)
                      ) : null
                    ) : null}
                  </span>
                ) : (
                  <span className="thread-presence">
                    {active.status === "pending"
                      ? active.initiator_id === user!.user_id
                        ? "request sent"
                        : "message request"
                      : "declined"}
                  </span>
                )}
                <div className="thread-tools">
                  {socketStatus === "closed" ? <span className="conv-tag">offline, retrying</span> : null}
                  <button type="button" className="quiet-link" onClick={() => { setBlockOpen(true); setReportOpen(false); }}>
                    Block
                  </button>
                  <button type="button" className="quiet-link" onClick={() => { setReportOpen((v) => !v); setBlockOpen(false); }}>
                    Report
                  </button>
                </div>
              </header>

              {blockOpen ? (
                <div className="well">
                  <span>Block {nameOf(otherId!, active.other_name)}? Neither of you can start a conversation again.</span>
                  <button type="button" className="quiet-link" onClick={() => void blockUser(otherId!)}>
                    Block
                  </button>
                  <button type="button" className="quiet-link" onClick={() => setBlockOpen(false)}>
                    Keep
                  </button>
                </div>
              ) : null}

              {reportOpen ? (
                <form
                  className="well"
                  onSubmit={(e) => {
                    e.preventDefault();
                    if (reportReason.trim()) void reportUser(otherId!, reportReason.trim());
                  }}
                >
                  <label htmlFor="report-reason">Why are you reporting this?</label>
                  <input
                    id="report-reason"
                    type="text"
                    value={reportReason}
                    onChange={(e) => setReportReason(e.target.value)}
                    placeholder="What happened"
                  />
                  <button type="submit" className="quiet-link">Send report</button>
                  <button type="button" className="quiet-link" onClick={() => setReportOpen(false)}>
                    Cancel
                  </button>
                </form>
              ) : null}

              {active.status !== "accepted" ? (
                <div className="request-banner">
                  {active.initiator_id === user!.user_id ? (
                    <>
                      <p className="request-title">Request sent</p>
                      <p>
                        {nameOf(otherId!, active.other_name)} sees this as a message request.
                        Replies and presence stay hidden until they accept.
                      </p>
                    </>
                  ) : active.status === "pending" ? (
                    <>
                      <p className="request-title">Message request</p>
                      <p>{nameOf(otherId!, active.other_name)} wants to start a conversation with you.</p>
                      <div className="btn-row">
                        <button type="button" className="btn" onClick={() => void respondToRequest(active.id, true)}>
                          Accept
                        </button>
                        <button type="button" className="quiet-link" onClick={() => void respondToRequest(active.id, false)}>
                          Decline
                        </button>
                      </div>
                    </>
                  ) : (
                    <>
                      <p className="request-title">Request declined</p>
                      <p>This conversation stays closed.</p>
                    </>
                  )}
                </div>
              ) : null}

              <div className="msg-list" ref={listRef}>
                {convExtras[active.id]?.loading && activeMessages.length === 0 ? (
                  <div aria-hidden="true">
                    <div className="skeleton-row"><div className="msg-skeleton" style={{ width: "55%" }} /></div>
                    <div className="skeleton-row"><div className="msg-skeleton" style={{ width: "40%", marginLeft: "auto" }} /></div>
                    <div className="skeleton-row"><div className="msg-skeleton" style={{ width: "60%" }} /></div>
                  </div>
                ) : null}

                {convExtras[active.id]?.error && activeMessages.length === 0 ? (
                  <div className="thread-state">
                    <p className="ts-title">The messages could not load.</p>
                    <p>Check your connection and try again.</p>
                    <button type="button" className="btn ts-action" onClick={() => void loadMessages(active.id, true)}>
                      Try again
                    </button>
                  </div>
                ) : null}

                {!convExtras[active.id]?.loading && activeMessages.length === 0 ? (
                  <div className="thread-state">
                    <p className="ts-title">Nothing here yet.</p>
                    <p>
                      {active.status === "accepted"
                        ? "Say hello to start."
                        : "The first message opens the conversation."}
                    </p>
                  </div>
                ) : null}

                {activeMessages.map((msg, i) => {
                  const prev = activeMessages[i - 1];
                  const showDay = !prev || dayOf(prev.created_at) !== dayOf(msg.created_at);
                  const own = msg.sender_id === user!.user_id;
                  const otherReceipt = receipts[active.id] ?? { delivered: 0, read: 0 };
                  const receipt = own && active.status === "accepted"
                    ? msg.seq <= otherReceipt.read ? "read" : msg.seq <= otherReceipt.delivered ? "delivered" : msg.state ? "" : "sent"
                    : "";
                  const deletableEveryone =
                    own && Date.now() - new Date(msg.created_at).getTime() < 48 * 3600 * 1000;
                  const canDelete = own && socketStatus === "open";
                  const openMenu = () => {
                    if (canDelete) setMsgMenu({ msg, deletableEveryone });
                  };
                  return (
                    <div key={msg.id}>
                      {showDay ? <div className="day">{dayOf(msg.created_at)}</div> : null}
                      <div
                        className={`msg ${own ? "own" : "other"}${msg.state === "failed" ? " is-failed" : ""}`}
                        onContextMenu={canDelete ? (e) => { e.preventDefault(); openMenu(); } : undefined}
                        onTouchStart={canDelete ? () => { clearPress(); pressTimer.current = setTimeout(openMenu, 500); } : undefined}
                        onTouchEnd={clearPress}
                        onTouchMove={clearPress}
                        onTouchCancel={clearPress}
                      >
                        {msg.deleted ? (
                          <p className="msg-deleted">This message was deleted.</p>
                        ) : (
                          <>
                            {msg.attachments && msg.attachments.length > 0 ? (
                              <div className="msg-attachments">
                                {msg.attachments.map((a) => (
                                  <img
                                    key={a.id}
                                    src={a.thumb_url ?? a.url}
                                    alt="Photo"
                                    width={320}
                                    height={320}
                                  />
                                ))}
                              </div>
                            ) : null}
                            {msg.body ? <p className="msg-body">{msg.body}</p> : null}
                          </>
                        )}
                        {msg.state === "failed" ? (
                          <>
                            <p className="msg-failed-note">Not sent.</p>
                            <div className="msg-tools">
                              <button type="button" className="quiet-link" onClick={() => void retry(msg.client_msg_id)}>
                                Try again
                              </button>
                            </div>
                          </>
                        ) : (
                          <>
                            <div className="msg-foot">
                              <span>{timeOf(msg.created_at)}</span>
                              {receipt ? (
                                <span className={`msg-receipt${receipt === "read" ? " is-read" : ""}`}>
                                  <ReceiptTicks kind={receipt} />
                                </span>
                              ) : msg.state === "sending" ? (
                                <span className="msg-receipt">sending</span>
                              ) : null}
                            </div>
                          </>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>

              <footer className="composer">
                {canSend.ok ? (
                  <form
                    className="composer-row"
                    onSubmit={(e) => {
                      e.preventDefault();
                      void send();
                    }}
                  >
                    <div className="field">
                      <label className="visually-hidden" htmlFor="message-body">Message</label>
                      <textarea
                        id="message-body"
                        rows={1}
                        maxLength={4000}
                        placeholder="Write a message"
                        value={draft}
                        onChange={(e) => {
                          setDraft(e.target.value);
                          const el = e.target as HTMLTextAreaElement;
                          el.style.height = "44px";
                          el.style.height = `${Math.min(el.scrollHeight, 144)}px`;
                          if (draft.length === 0 || e.target.value.length % 3 === 0) sendTyping();
                        }}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" && !e.shiftKey) {
                            e.preventDefault();
                            void send();
                          }
                        }}
                      />
                    </div>
                    <button type="submit" className={`btn${sendBusy ? " is-busy" : ""}`} disabled={sendBusy || !draft.trim()}>
                      Send
                    </button>
                  </form>
                ) : (
                  <p className="conv-tag">{canSend.why || "Sending is locked for this conversation."}</p>
                )}
              </footer>

              {msgMenu ? (
                <div className="msg-menu-overlay" onClick={() => setMsgMenu(null)}>
                  <div className="msg-menu" onClick={(e) => e.stopPropagation()}>
                    <p className="msg-menu-preview">
                      {msgMenu.msg.deleted
                        ? "Deleted message"
                        : msgMenu.msg.body ?? "Photo"}
                    </p>
                    {msgMenu.deletableEveryone ? (
                      <button
                        type="button"
                        className="msg-menu-item is-destructive"
                        onClick={() => { deleteMessage(msgMenu.msg, "everyone"); setMsgMenu(null); }}
                      >
                        Delete for everyone
                      </button>
                    ) : null}
                    <button
                      type="button"
                      className="msg-menu-item is-destructive"
                      onClick={() => { deleteMessage(msgMenu.msg, "me"); setMsgMenu(null); }}
                    >
                      Delete for me
                    </button>
                    <button
                      type="button"
                      className="msg-menu-item is-cancel"
                      onClick={() => setMsgMenu(null)}
                    >
                      Cancel
                    </button>
                  </div>
                </div>
              ) : null}
            </>
          ) : (
            <div className="thread-state">
              <p className="ts-title">Pick a conversation</p>
              <p>Choose a thread on the left, or find a friend by username to start one.</p>
            </div>
          )}
        </section>
      </div>
    </main>
  );
}

function sortMessages(list: ChatMessage[]): ChatMessage[] {
  return [...list].sort((a, b) => {
    if (a.state && !b.state) return 1;
    if (!a.state && b.state) return -1;
    if (a.seq !== b.seq) return a.seq - b.seq;
    return new Date(a.created_at).getTime() - new Date(b.created_at).getTime();
  });
}

function mergeConversations(prev: Conversation[], incoming: Conversation[]): Conversation[] {
  const byId = new Map(prev.map((c) => [c.id, c]));
  for (const c of incoming) byId.set(c.id, c);
  return Array.from(byId.values());
}
