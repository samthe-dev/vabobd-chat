"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { useAuth } from "@/lib/auth-context";
import { api } from "@/lib/api";

function initialsOf(name: string): string {
  return (
    name
      .trim()
      .split(/\s+/)
      .slice(0, 2)
      .map((w) => w.charAt(0).toUpperCase())
      .join("") || "?"
  );
}

export default function SettingsPage() {
  const { user, accessToken, refresh, setUser, ready, logout } = useAuth();
  const router = useRouter();

  const [name, setName] = useState("");
  const [presence, setPresence] = useState(true);
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (ready && !user) router.replace("/login");
  }, [ready, user, router]);

  useEffect(() => {
    if (user) {
      setName(user.display_name);
      setPresence(user.show_presence);
    }
  }, [user]);

  if (!ready || !user) {
    return (
      <main className="settings-shell">
        <div className="thread-state">
          <p>Loading…</p>
        </div>
      </main>
    );
  }

  const dirty = name.trim() !== user.display_name || presence !== user.show_presence;

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!accessToken || busy || !dirty) return;
    setBusy(true);
    setError(null);
    setSaved(false);
    try {
      const updated = await api.updateMe(accessToken, {
        display_name: name.trim(),
        show_presence: presence,
      });
      setUser(updated);
      setSaved(true);
      setTimeout(() => setSaved(false), 2500);
    } catch (err) {
      if (err instanceof Error && err.message === "unauthorized") {
        const next = await refresh();
        if (next) {
          try {
            const updated = await api.updateMe(next, {
              display_name: name.trim(),
              show_presence: presence,
            });
            setUser(updated);
            setSaved(true);
            setTimeout(() => setSaved(false), 2500);
          } catch {
            setError("Could not save. Try again.");
          }
        } else {
          setError("Session expired. Log in again.");
        }
      } else {
        setError("Could not save. Try again.");
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <main className="settings-shell">
      <nav className="settings-rail" aria-label="Settings">
        <Link className="back-row" href="/chat">
          <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M10 3L5 8L10 13" />
          </svg>
          Chats
        </Link>

        <div className="profile-summary">
          <span className="conv-avatar" aria-hidden="true">{initialsOf(user.display_name)}</span>
          <span className="summary-col">
            <span className="summary-name">{user.display_name}</span>
            <span className="summary-about">@{user.username ?? user.email}</span>
          </span>
        </div>

        <div className="settings-menu">
          <a href="/settings" className="is-active" aria-current="page">Account</a>
          <a href="/settings" aria-disabled="true" onClick={(e) => e.preventDefault()}>Privacy</a>
          <a href="/settings" aria-disabled="true" onClick={(e) => e.preventDefault()}>Notifications</a>
          <a href="/chat">Chats</a>
          <button type="button" onClick={() => void logout().then(() => router.replace("/login"))}>
            Log out
          </button>
        </div>
      </nav>

      <section className="settings-main">
        <form className="settings-col" onSubmit={save}>
          <span className="settings-eyebrow">Settings / Account</span>
          <h1 className="settings-title">Profile</h1>

          <div className="settings-head">
            <span className="conv-avatar" aria-hidden="true">{initialsOf(user.display_name)}</span>
            <span className="head-col">
              <span className="head-name">{user.display_name}</span>
              <span className="head-status">
                {user.email_verified ? "Verified" : "Email not verified"}
              </span>
            </span>
          </div>

          <div className="field-block">
            <label className="field-label" htmlFor="display-name">Name</label>
            <input
              id="display-name"
              type="text"
              value={name}
              maxLength={80}
              autoComplete="name"
              onChange={(e) => setName(e.target.value)}
            />
            <span className="field-hint">Your name as contacts will see it.</span>
          </div>
          <hr className="field-hair" />

          <div className="field-block">
            <span className="field-label">About</span>
            <input type="text" value={`@${user.username ?? user.email}`} disabled readOnly aria-label="Username" />
            <span className="field-hint">Usernames change on a 14-day cooldown.</span>
          </div>
          <hr className="field-hair" />

          <div className="field-block">
            <span className="field-label">Phone</span>
            <input type="text" value={user.email} disabled readOnly aria-label="Email" />
            <span className="field-hint">Verified. Hidden from your contacts.</span>
          </div>
          <hr className="field-hair" />

          <div className="field-block">
            <label className="field-label" htmlFor="show-presence">
              <input
                id="show-presence"
                type="checkbox"
                checked={presence}
                onChange={(e) => setPresence(e.target.checked)}
              />
              {" "}Show last seen
            </label>
            <span className="field-hint">Contacts see when you were last online.</span>
          </div>

          {error ? <p className="settings-error">{error}</p> : null}

          <div className="settings-actions">
            <button type="submit" className="btn" disabled={busy || !dirty || !name.trim()}>
              Save changes
            </button>
            <button
              type="button"
              className="btn-secondary"
              onClick={() => {
                setName(user.display_name);
                setPresence(user.show_presence);
              }}
              disabled={!dirty || busy}
            >
              Cancel
            </button>
            {saved ? <span className="settings-toast">Saved</span> : null}
          </div>
        </form>
      </section>
    </main>
  );
}
