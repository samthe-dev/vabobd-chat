"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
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

export default function LoginPage() {
  const { login } = useAuth();
  const router = useRouter();
  const { busy, error, setError, run } = useSubmit();
  const [identifier, setIdentifier] = useState("");
  const [password, setPassword] = useState("");

  async function onSubmit() {
    if (!identifier.trim()) return setError("Please enter your email or username.");
    if (!password) return setError("Please enter your password.");

    await run(async () => {
      await login(identifier.trim(), password);
      router.replace("/");
    });
  }

  return (
    <AuthShell title="Log in">
      <Form onSubmit={onSubmit}>
        <TextField label="Email or username" value={identifier} onChange={setIdentifier} autoComplete="username" />
        <TextField label="Password" type="password" value={password} onChange={setPassword} autoComplete="current-password" />
        <FormMessage kind="error" text={error} />
        <SubmitButton busy={busy}>Log in</SubmitButton>
      </Form>
      <p style={{ margin: "0 0 0.5rem", fontSize: "0.9rem" }}>
        <Link href="/forgot-password" style={{ color: "#4b5563" }}>
          Forgot your password?
        </Link>
      </p>
      <p style={{ margin: 0, fontSize: "0.9rem", color: "#4b5563" }}>
        No account yet?{" "}
        <Link href="/signup" style={{ color: "#111827", fontWeight: 600 }}>
          Sign up
        </Link>
      </p>
    </AuthShell>
  );
}
