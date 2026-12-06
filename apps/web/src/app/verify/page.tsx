"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, useEffect, useState } from "react";
import { apiErrorMessage, AuthShell, FormMessage } from "@/components/form";
import { api } from "@/lib/api";

function VerifyInner() {
  const token = useSearchParams().get("token") ?? "";
  const [state, setState] = useState<"pending" | "done" | "failed">("pending");
  const [message, setMessage] = useState("");

  useEffect(() => {
    if (!token) {
      setState("failed");
      setMessage("Missing verification token.");
      return;
    }
    setState("pending");
    api
      .verifyEmail(token)
      .then(() => {
        setState("done");
        setMessage("Email verified! You can now log in.");
      })
      .catch((err: unknown) => {
        setState("failed");
        setMessage(apiErrorMessage(err));
      });
  }, [token]);

  return (
    <AuthShell title="Email verification">
      {state === "pending" && <p style={{ margin: 0, color: "#4b5563" }}>Verifying…</p>}
      {state === "done" && <FormMessage kind="success" text={message} />}
      {state === "failed" && <FormMessage kind="error" text={message} />}
      <p style={{ margin: 0, fontSize: "0.9rem" }}>
        <Link href="/login" style={{ color: "#111827", fontWeight: 600 }}>
          Go to login →
        </Link>
      </p>
    </AuthShell>
  );
}

export default function VerifyPage() {
  return (
    <Suspense fallback={<AuthShell title="Email verification" />}>
      <VerifyInner />
    </Suspense>
  );
}
