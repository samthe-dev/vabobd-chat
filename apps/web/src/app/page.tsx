"use client";

import Link from "next/link";
import { useAuth } from "@/lib/auth-context";

export default function Home() {
  const { user, ready, logout } = useAuth();

  if (!ready) {
    return (
      <main style={{ display: "flex", minHeight: "100vh", alignItems: "center", justifyContent: "center" }}>
        <p style={{ color: "#4b5563" }}>Loading…</p>
      </main>
    );
  }

  if (!user) {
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
      <h1 style={{ fontSize: "2rem", margin: "0 0 0.5rem" }}>vabobd chat</h1>
      <p style={{ margin: "0 0 1rem", color: "#4b5563" }}>
        Signed in as <strong>{user.display_name}</strong> ({user.email})
      </p>
      {!user.email_verified && (
        <p
          style={{
            margin: "0 0 1rem",
            padding: "0.6rem 1rem",
            backgroundColor: "#fef3c7",
            color: "#92400e",
            borderRadius: "8px",
            fontSize: "0.9rem",
            maxWidth: "32rem",
          }}
        >
          Your email is not verified yet — check your inbox for the verification link.
          You can log in, but messaging stays locked until you verify.
        </p>
      )}
      <p style={{ margin: "0 0 1.5rem", color: "#9ca3af", fontSize: "0.9rem" }}>
        The chat UI is the next step.
      </p>
      <button
        onClick={() => void logout()}
        style={{
          padding: "0.55rem 1.25rem",
          border: "1px solid #d1d5db",
          borderRadius: "8px",
          background: "none",
          fontWeight: 600,
          cursor: "pointer",
        }}
      >
        Log out
      </button>
    </main>
  );
}
