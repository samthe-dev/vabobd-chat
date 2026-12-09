"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { useAuth } from "@/lib/auth-context";
import { api, ApiError } from "@/lib/api";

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

type SettingsSection = "account" | "privacy";

export default function SettingsPage() {
  const { user, accessToken, refresh, setUser, ready, logout } = useAuth();
  const router = useRouter();

  const [section, setSection] = useState<SettingsSection>("account");
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [usernameDraft, setUsernameDraft] = useState("");
  const [editingUsername, setEditingUsername] = useState(false);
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
      setUsernameDraft(user.username ?? "");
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

  const dirty = name.trim() !== user.display_name;
  const dirtyPresence = presence !== user.show_presence;

  const patchMe = async (patch: { display_name?: string; show_presence?: boolean }) => {
    if (!accessToken || busy) return;
    setBusy(true);
    setError(null);
    setSaved(false);
    try {
      const updated = await api.updateMe(accessToken, patch);
      setUser(updated);
      setSaved(true);
      setTimeout(() => setSaved(false), 2500);
    } catch (err) {
      if (err instanceof Error && err.message === "unauthorized") {
        const next = await refresh();
        if (next) {
          try {
            const updated = await api.updateMe(next, patch);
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

  const saveAccount = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!dirty || !name.trim()) return;
    await patchMe({ display_name: name.trim() });
  };

  const savePrivacy = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!dirtyPresence) return;
    await patchMe({ show_presence: presence });
  };

  const claimUsername = async () => {
    const u = usernameDraft.trim().toLowerCase();
    if (!accessToken || busy || !u) return;
    setBusy(true);
    setError(null);
    setSaved(false);
    try {
      const res = await api.setUsername(accessToken, u);
      setUser({ ...user, username: res.username });
      setEditingUsername(false);
      setSaved(true);
      setTimeout(() => setSaved(false), 2500);
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.code === "invalid_username") setError("Use 3–30 characters: a–z, 0–9 and underscores.");
        else if (err.code === "username_taken") setError("That username is taken.");
        else if (err.code === "username_change_cooldown") setError("You can change your username again in 14 days.");
        else setError("Could not save. Try again.");
      } else if (err instanceof Error && err.message === "unauthorized") {
        const next = await refresh();
        if (!next) setError("Session expired. Log in again.");
        else {
          try {
            const res = await api.setUsername(next, u);
            setUser({ ...user, username: res.username });
            setEditingUsername(false);
            setSaved(true);
            setTimeout(() => setSaved(false), 2500);
          } catch {
            setError("Could not save. Try again.");
          }
        }
      } else {
        setError("Could not save. Try again.");
      }
    } finally {
      setBusy(false);
    }
  };

  const usernameValid = /^[a-z][a-z0-9_]{2,29}$/.test(usernameDraft.trim().toLowerCase());

  return (
    <main className={open ? "settings-shell view-section" : "settings-shell"}>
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
            <button type="button" className="hero-name" onClick={() => { setSection("account"); setOpen(true); }}>
              {user.display_name}
              <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M4 6l4 4l4-4" />
              </svg>
            </button>
            {user.username ? <span className="hero-username">@{user.username}</span> : null}
          </span>
        </div>

        <div className="settings-menu">
          <button type="button" className={section === "account" ? "is-active" : undefined} aria-current={section === "account" ? "page" : undefined} onClick={() => { setSection("account"); setOpen(true); }}>
            <svg className="menu-icon" viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M8 1.5l5 1.8v4.2c0 3.2-2.1 5.2-5 6.5-2.9-1.3-5-3.3-5-6.5V3.3L8 1.5z" />
            </svg>
            <span className="menu-col">
              <span className="menu-label">Account</span>
              <span className="menu-desc">Security notifications, change number</span>
            </span>
          </button>
          <button type="button" className={section === "privacy" ? "is-active" : undefined} aria-current={section === "privacy" ? "page" : undefined} onClick={() => { setSection("privacy"); setOpen(true); }}>
            <svg className="menu-icon" viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <rect x="3" y="7" width="10" height="7" rx="1" />
              <path d="M5.5 7V5a2.5 2.5 0 015 0v2" />
            </svg>
            <span className="menu-col">
              <span className="menu-label">Privacy</span>
              <span className="menu-desc">Blocked contacts, disappearing messages</span>
            </span>
          </button>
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
        {section === "account" ? (
        <form className="settings-col" onSubmit={saveAccount}>
          <button type="button" className="settings-back" onClick={() => setOpen(false)}>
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
            <span className="field-label">Username</span>
            {user.username && !editingUsername ? (
              <>
                <input type="text" value={`@${user.username}`} disabled readOnly aria-label="Username" />
                <span className="field-hint">Usernames change on a 14-day cooldown.</span>
                <button type="button" className="btn-secondary" onClick={() => { setEditingUsername(true); setUsernameDraft(user.username ?? ""); }}>
                  Change username
                </button>
              </>
            ) : (
              <>
                <input
                  type="text"
                  value={usernameDraft}
                  maxLength={30}
                  autoComplete="off"
                  spellCheck={false}
                  placeholder="claim_your_name"
                  aria-label="Username"
                  onChange={(e) => setUsernameDraft(e.target.value.toLowerCase())}
                />
                <span className="field-hint">
                  {user.username
                    ? "First change is free. After that, a 14-day cooldown applies."
                    : "3–30 characters. a–z, 0–9 and underscores."}
                </span>
                <div className="settings-actions">
                  <button type="button" className="btn" onClick={() => void claimUsername()} disabled={busy || !usernameValid}>
                    {user.username ? "Save username" : "Claim username"}
                  </button>
                  {user.username ? (
                    <button
                      type="button"
                      className="btn-secondary"
                      onClick={() => { setEditingUsername(false); setUsernameDraft(user.username ?? ""); }}
                      disabled={busy}
                    >
                      Cancel
                    </button>
                  ) : null}
                </div>
              </>
            )}
          </div>
          <hr className="field-hair" />

          <div className="field-block">
            <span className="field-label">Email</span>
            <input type="text" value={user.email} disabled readOnly aria-label="Email" />
            <span className="field-hint">{user.email_verified ? "Verified. Hidden from your contacts." : "Not verified yet."}</span>
          </div>
          <hr className="field-hair" />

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
              }}
              disabled={!dirty || busy}
            >
              Cancel
            </button>
            {saved ? <span className="settings-toast">Saved</span> : null}
          </div>
        </form>
        ) : (
        <form className="settings-col" onSubmit={savePrivacy}>
          <button type="button" className="settings-back" onClick={() => setOpen(false)}>
            <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M10 3L5 8L10 13" />
            </svg>
            Settings
          </button>
          <span className="settings-eyebrow">Settings / Privacy</span>
          <h1 className="settings-title">Privacy</h1>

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
            <button type="submit" className="btn" disabled={busy || !dirtyPresence}>
              Save changes
            </button>
            <button
              type="button"
              className="btn-secondary"
              onClick={() => setPresence(user.show_presence)}
              disabled={!dirtyPresence || busy}
            >
              Cancel
            </button>
            {saved ? <span className="settings-toast">Saved</span> : null}
          </div>
        </form>
        )}
      </section>
    </main>
  );
}
