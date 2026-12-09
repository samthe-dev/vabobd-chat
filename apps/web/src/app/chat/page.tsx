"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";
import { useAuth } from "@/lib/auth-context";
import ChatScreen from "@/components/chat/ChatScreen";

export default function ChatPage() {
  const { user, ready } = useAuth();
  const router = useRouter();

  useEffect(() => {
    if (ready && !user) router.replace("/login");
  }, [ready, user, router]);

  if (!ready || !user) {
    return (
      <main className="chat-shell">
        <div className="thread-state">
          <p>Loading…</p>
        </div>
      </main>
    );
  }

  return <ChatScreen />;
}
