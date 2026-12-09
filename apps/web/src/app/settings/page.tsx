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
  const [showForm, setShowForm] = useState(false);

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
    <main className={showForm ? "settings-shell view-account" : "settings-shell"}>
      <nav className="settings-rail" aria-label="Settings">
        <Link className="back-row" href="/chat">
          <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M10 3L5 8L10 13" />
          </svg>
          Chats
        </Link>

        <div className="profile-hero">
          <span className="conv-avatar" aria-hidden="true">{initialsOf(user.display_name)}</span>
          <span className="hero-col">
            <button type="button" className="hero-name" onClick={() => setShowForm(true)}>
              {user.display_name}
              <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M4 6l4 4l4-4" />
              </svg>
            </button>
            <span className="hero-username">@{user.username ?? user.email}</span>
          </span>
        </div>

        <div className="settings-menu">
          <button type="button" className="is-active" aria-current="page" onClick={() => setShowForm(true)}>
            <svg className="menu-icon" viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M8 1.5l5 1.8v4.2c0 3.2-2.1 5.2-5 6.5-2.9-1.3-5-3.3-5-6.5V3.3L8 1.5z" />
            </svg>
            <span className="menu-col">
              <span className="menu-label">Account</span>
              <span className="menu-desc">Security notifications, change number</span>
            </span>
          </button>
          <a href="/settings" aria-disabled="true" onClick={(e) => e.preventDefault()}>
            <svg className="menu-icon" viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <rect x="3" y="7" width="10" height="7" rx="1" />
              <path d="M5.5 7V5a2.5 2.5 0 015 0v2" />
            </svg>
            <span className="menu-col">
              <span className="menu-label">Privacy</span>
              <span className="menu-desc">Blocked contacts, disappearing messages</span>
            </span>
          </a>
          <a href="/settings" aria-disabled="true" onClick={(e) => e.preventDefault()}>
            <svg className="menu-icon" viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M3.5 11V7a4.5 4.5 0 019 0v4l1.5 1.5h-12L3.5 11z" />
              <path d="M6.8 13.5a1.3 1.3 0 002.4 0" />
            </svg>
            <span className="menu-col">
              <span className="menu-label">Notifications</span>
              <span className="menu-desc">Messages, group and call tones</span>
            </span>
          </a>
          <a href="/chat">
            <svg className="menu-icon" viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M2 3.5A1.5 1.5 0 013.5 2h9A1.5 1.5 0 0114 3.5v6a1.5 1.5 0 01-1.5 1.5H6l-3 3v-3h-.5A1.5 1.5 0 012 9.5v-6z" />
            </svg>
            <span className="menu-col">
              <span className="menu-label">Chats</span>
              <span className="menu-desc">Back to your conversations</span>
            </span>
          </a>
          <button type="button" onClick={() => void logout().then(() => router.replace("/login"))}>
            <svg className="menu-icon" viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M6 2H3.5A1.5 1.5 0 002 3.5v9A1.5 1.5 0 003.5 14H6" />
              <path d="M10.5 5l3 3-3 3M13 8H6" />
            </svg>
            <span className="menu-col">
              <span className="menu-label">Log out</span>
              <span className="menu-desc">Sign out of this device</span>
            </span>
          </button>
        </div>
      </nav>

      <section className="settings-main">
        <form className="settings-col" onSubmit={save}>
          <button type="button" className="settings-back" onClick={() => setShowForm(false)}>
            <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M10 3L5 8L10 13" />
            </svg>
            Settings
          </button>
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
