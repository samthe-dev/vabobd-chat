"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import {
  apiErrorMessage,
  AuthShell,
  Form,
  FormMessage,
  SubmitButton,
  TextField,
  useSubmit,
} from "@/components/form";
import { api } from "@/lib/api";

function ResetInner() {
  const token = useSearchParams().get("token") ?? "";
  const { busy, error, setError, success, setSuccess, run } = useSubmit();
  const [password, setPassword] = useState("");

  async function onSubmit() {
    if (!token) return setError("Missing reset token.");
    if (password.length < 8 || password.length > 128)
      return setError("Password must be 8–128 characters.");

    await run(async () => {
      await api.resetPassword(token, password);
      setSuccess("Password reset! You can now log in with your new password.");
    });
  }

  if (success) {
    return (
      <AuthShell title="Password reset">
        <FormMessage kind="success" text={success} />
        <p style={{ margin: 0, fontSize: "0.9rem" }}>
          <Link href="/login" style={{ color: "#111827", fontWeight: 600 }}>
            Go to login →
          </Link>
        </p>
      </AuthShell>
    );
  }

  return (
    <AuthShell title="Reset password">
      <Form onSubmit={onSubmit}>
        <TextField
          label="New password (8–128 characters)"
          type="password"
          value={password}
          onChange={setPassword}
          autoComplete="new-password"
        />
        <FormMessage kind="error" text={error} />
        <SubmitButton busy={busy}>Reset password</SubmitButton>
      </Form>
    </AuthShell>
  );
}

export default function ResetPasswordPage() {
  return (
    <Suspense fallback={<AuthShell title="Reset password" />}>
      <ResetInner />
    </Suspense>
  );
}
