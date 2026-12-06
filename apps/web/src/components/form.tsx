"use client";

import type { ChangeEvent, FormEvent, ReactNode } from "react";
import { useState } from "react";
import { ApiError } from "@/lib/api";

// Maps backend error codes to user-facing copy (REQUIREMENTS §4: generic
// messages for credential errors — no email enumeration).
export function apiErrorMessage(err: unknown): string {
  if (!(err instanceof ApiError)) return "Something went wrong. Please try again.";
  switch (err.code) {
    case "invalid_credentials":
      return "Incorrect email/username or password.";
    case "invalid_input":
      return "Please check the fields — email must be valid and password 8–128 characters.";
    case "invalid_token":
      return "This link is invalid, expired, or already used.";
    case "rate_limited":
      return "Too many attempts. Please try again later.";
    case "bad_origin":
    case "csrf_header_required":
      return "Request blocked. Please open the app from the correct site.";
    case "internal":
      return "Server error. Please try again later.";
    default:
      return "Something went wrong. Please try again.";
  }
}

const inputStyle: React.CSSProperties = {
  boxSizing: "border-box",
  width: "100%",
  padding: "0.6rem 0.75rem",
  fontSize: "1rem",
  border: "1px solid #d1d5db",
  borderRadius: "8px",
  outline: "none",
};

const labelStyle: React.CSSProperties = {
  display: "block",
  fontSize: "0.875rem",
  fontWeight: 600,
  color: "#374151",
  marginBottom: "0.35rem",
};

export function AuthShell({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <main
      style={{
        minHeight: "100vh",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        padding: "1rem",
        backgroundColor: "#f9fafb",
      }}
    >
      <div
        style={{
          width: "100%",
          maxWidth: "24rem",
          backgroundColor: "#ffffff",
          border: "1px solid #e5e7eb",
          borderRadius: "12px",
          padding: "2rem",
        }}
      >
        <h1 style={{ fontSize: "1.5rem", margin: "0 0 1.25rem", textAlign: "center" }}>
          {title}
        </h1>
        {children}
      </div>
    </main>
  );
}

export function TextField({
  label,
  type = "text",
  value,
  onChange,
  required = true,
  autoComplete,
}: {
  label: string;
  type?: string;
  value: string;
  onChange: (v: string) => void;
  required?: boolean;
  autoComplete?: string;
}) {
  return (
    <div style={{ marginBottom: "1rem" }}>
      <label style={labelStyle}>{label}</label>
      <input
        style={inputStyle}
        type={type}
        value={value}
        required={required}
        autoComplete={autoComplete}
        onChange={(e: ChangeEvent<HTMLInputElement>) => onChange(e.target.value)}
      />
    </div>
  );
}

export function SubmitButton({ busy, children }: { busy: boolean; children: ReactNode }) {
  return (
    <button
      type="submit"
      disabled={busy}
      style={{
        width: "100%",
        padding: "0.65rem",
        fontSize: "1rem",
        fontWeight: 600,
        color: "#ffffff",
        backgroundColor: busy ? "#9ca3af" : "#111827",
        border: "none",
        borderRadius: "8px",
        cursor: busy ? "default" : "pointer",
        marginBottom: "1rem",
      }}
    >
      {busy ? "Please wait…" : children}
    </button>
  );
}

export function FormMessage({ kind, text }: { kind: "error" | "success"; text: string }) {
  if (!text) return null;
  return (
    <p
      style={{
        margin: "0 0 1rem",
        padding: "0.6rem 0.75rem",
        borderRadius: "8px",
        fontSize: "0.875rem",
        backgroundColor: kind === "error" ? "#fef2f2" : "#f0fdf4",
        color: kind === "error" ? "#b91c1c" : "#15803d",
      }}
    >
      {text}
    </p>
  );
}

export function Form({
  onSubmit,
  children,
}: {
  onSubmit: () => Promise<void>;
  children: ReactNode;
}) {
  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        void onSubmit();
      }}
    >
      {children}
    </form>
  );
}

export function useSubmit() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState("");

  async function run(fn: () => Promise<void>) {
    setBusy(true);
    setError("");
    setSuccess("");
    try {
      await fn();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Something went wrong");
    } finally {
      setBusy(false);
    }
  }

  return { busy, error, setError, success, setSuccess, run };
}
