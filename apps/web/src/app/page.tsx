"use client";

import Link from "next/link";
import { useAuth } from "@/lib/auth-context";
import ChatScreen from "@/components/chat/ChatScreen";

export default function Home() {
  const { user, ready } = useAuth();

  if (!ready) {
    return (
      <main className="chat-shell">
        <div className="thread-state">
          <p>Loading…</p>
        </div>
      </main>
    );
  }

  if (user) {
    return <ChatScreen />;
  }

  return (
    <main
      style={{
        alignItems: "center",
        display: "flex",
        flexDirection: "column",
        justifyContent: "center",
        minHeight: "100vh",
        padding: "2rem",
        textAlign: "center",
      }}
    >
      <h1 style={{ fontSize: "2rem", margin: "0 0 1rem" }}>vabobd chat</h1>
      <p style={{ margin: "0 0 1.5rem", color: "#4b5563" }}>
        Private 1:1 messaging. Sign up or log in to get started.
      </p>
      <div style={{ display: "flex", gap: "0.75rem" }}>
        <Link
          href="/signup"
          style={{
            padding: "0.6rem 1.25rem",
            backgroundColor: "#111827",
            color: "#ffffff",
            borderRadius: "8px",
            fontWeight: 600,
            textDecoration: "none",
          }}
        >
          Sign up
        </Link>
        <Link
          href="/login"
          style={{
            padding: "0.6rem 1.25rem",
            border: "1px solid #d1d5db",
            borderRadius: "8px",
            fontWeight: 600,
            textDecoration: "none",
            color: "#111827",
          }}
        >
          Log in
        </Link>
      </div>
    </main>
  );
}
