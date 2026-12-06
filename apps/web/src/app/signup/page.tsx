"use client";

import Link from "next/link";
import { useState } from "react";
import {
  apiErrorMessage,
  AuthShell,
  Form,
  FormMessage,
  SubmitButton,
  TextField,
  useSubmit,
} from "@/components/form";
import { useAuth } from "@/lib/auth-context";

export default function SignupPage() {
  const { signup } = useAuth();
  const { busy, error, setError, success, setSuccess, run } = useSubmit();
  const [displayName, setDisplayName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");

  async function onSubmit() {
    if (!displayName.trim()) return setError("Please enter your name.");
    if (!email.includes("@")) return setError("Please enter a valid email address.");
    if (password.length < 8 || password.length > 128)
      return setError("Password must be 8–128 characters.");

    await run(async () => {
      await signup(email.trim(), password, displayName.trim());
      setSuccess("Account created! Check your email to verify your account.");
      setPassword("");
    });
  }

  if (success) {
    return (
      <AuthShell title="Check your email">
        <FormMessage kind="success" text={success} />
        <p style={{ margin: "0 0 1rem", color: "#4b5563", fontSize: "0.9rem" }}>
          We sent a verification link valid for 24 hours. After verifying, you can log in.
        </p>
        <Link href="/login" style={{ color: "#111827", fontWeight: 600 }}>
          Go to login →
        </Link>
      </AuthShell>
    );
  }

  return (
    <AuthShell title="Create your account">
      <Form onSubmit={onSubmit}>
        <TextField label="Display name" value={displayName} onChange={setDisplayName} autoComplete="name" />
        <TextField label="Email" type="email" value={email} onChange={setEmail} autoComplete="email" />
        <TextField label="Password (8–128 characters)" type="password" value={password} onChange={setPassword} autoComplete="new-password" />
        <FormMessage kind="error" text={error} />
        <SubmitButton busy={busy}>Sign up</SubmitButton>
      </Form>
      <p style={{ margin: 0, fontSize: "0.9rem", color: "#4b5563" }}>
        Already have an account?{" "}
        <Link href="/login" style={{ color: "#111827", fontWeight: 600 }}>
          Log in
        </Link>
      </p>
    </AuthShell>
  );
}
