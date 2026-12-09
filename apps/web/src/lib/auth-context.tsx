"use client";

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { api, apiRequest, ApiError, type User } from "./api";

type AuthContextValue = {
  user: User | null;
  // Access token lives in memory only (REQUIREMENTS §4) — never localStorage.
  accessToken: string | null;
  ready: boolean;
  // Silent refresh; returns the new access token or null.
  refresh: () => Promise<string | null>;
  // Calls the API with the current token; on 401 refreshes once and retries.
  authFetch: <T>(path: string) => Promise<T>;
  login: (identifier: string, password: string) => Promise<void>;
  signup: (email: string, password: string, displayName: string) => Promise<string>;
  logout: () => Promise<void>;
  setUser: (user: User | null) => void;
};

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null);
  const [accessToken, setAccessToken] = useState<string | null>(null);
  const [ready, setReady] = useState(false);

  // Guard so concurrent/strict-mode calls share one refresh — the token
  // rotates on every use, and reuse revokes the whole family.
  const refreshInflight = useRef<Promise<string | null> | null>(null);

  const refresh = useCallback(async (): Promise<string | null> => {
    if (refreshInflight.current) return refreshInflight.current;
    const p = (async () => {
      try {
        const res = await api.refresh();
        setAccessToken(res.access_token);
        const me = await api.me(res.access_token);
        setUser(me);
        return res.access_token;
      } catch {
        setAccessToken(null);
        setUser(null);
        return null;
      } finally {
        refreshInflight.current = null;
      }
    })();
    refreshInflight.current = p;
    return p;
  }, []);

  useEffect(() => {
    // Silent refresh on load: works only when a refresh cookie is present.
    refresh().finally(() => setReady(true));
  }, [refresh]);

  const authFetch = useCallback(
    async <T,>(path: string): Promise<T> => {
      const token = accessToken ?? (await refresh());
      if (!token) throw new ApiError(401, "unauthorized");
      try {
        return await apiRequest<T>(path, { token });
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          const next = await refresh();
          if (!next) throw err;
          return await apiRequest<T>(path, { token: next });
        }
        throw err;
      }
    },
    [accessToken, refresh],
  );

  const login = useCallback(async (identifier: string, password: string) => {
    const res = await api.login(identifier, password);
    setAccessToken(res.access_token);
    setUser(res.user);
  }, []);

  const signup = useCallback(async (email: string, password: string, displayName: string) => {
    const res = await api.register({ email, password, display_name: displayName });
    return res.message;
  }, []);

  const logout = useCallback(async () => {
    try {
      await api.logout();
    } finally {
      setAccessToken(null);
      setUser(null);
    }
  }, []);

  return (
    <AuthContext.Provider
      value={{ user, accessToken, ready, refresh, authFetch, login, signup, logout, setUser }}
    >
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used within AuthProvider");
  return ctx;
}
