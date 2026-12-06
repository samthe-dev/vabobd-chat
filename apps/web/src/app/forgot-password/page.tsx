"use client";

import Link from "next/link";
import { useState } from "react";
import {
  AuthShell,
  Form,
  FormMessage,
  SubmitButton,
  TextField,
  useSubmit,
} from "@/components/form";
import { api } from "@/lib/api";

export default function ForgotPasswordPage() {
  const { busy, success, setSuccess, run } = useSubmit();
  const [email, setEmail] = useState("");

  async function onSubmit() {
    await run(async () => {
      // Backend always returns 200 (no email enumeration).
      await api.requestPasswordReset(email.trim());
      setSuccess("If that email is registered, a reset link has been sent.");
    });
  }

  return (
    <AuthShell title="Forgot password">
      {success ? (
        <>
          <FormMessage kind="success" text={success} />
          <p style={{ margin: 0, fontSize: "0.9rem" }}>
            <Link href="/login" style={{ color: "#111827", fontWeight: 600 }}>
              Back to login →
            </Link>
          </p>
        </>
      ) : (
        <>
          <p style={{ margin: "0 0 1rem", color: "#4b5563", fontSize: "0.9rem" }}>
            Enter your account email and we will send you a reset link (valid for 1 hour).
          </p>
          <Form onSubmit={onSubmit}>
            <TextField label="Email" type="email" value={email} onChange={setEmail} autoComplete="email" />
            <SubmitButton busy={busy}>Send reset link</SubmitButton>
          </Form>
          <p style={{ margin: 0, fontSize: "0.9rem" }}>
            <Link href="/login" style={{ color: "#4b5563" }}>
              Back to login
            </Link>
          </p>
        </>
      )}
    </AuthShell>
  );
}
