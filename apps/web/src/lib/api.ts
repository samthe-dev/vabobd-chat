// Same host family as the frontend (localhost) so the SameSite=Lax refresh
// cookie flows: 127.0.0.1 and localhost are different sites to the browser.
const API_URL = process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8567";

export type User = {
  user_id: string;
  email: string;
  display_name: string;
  username: string | null;
  email_verified: boolean;
  show_presence: boolean;
  avatar_version: number | null;
};

export type LoginResponse = {
  access_token: string;
  token_type: string;
  expires_in: number;
  user: User;
};

export class ApiError extends Error {
  status: number;
  code: string;

  constructor(status: number, code: string) {
    super(code);
    this.status = status;
    this.code = code;
  }
}

type RequestOptions = {
  method?: string;
  body?: unknown;
  token?: string | null;
};

// The backend requires X-Requested-With on cookie endpoints (CSRF, docs §4)
// and returns {"error": "<code>"} for every failure.
export async function apiRequest<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = {
    "X-Requested-With": "XMLHttpRequest",
  };
  if (opts.body !== undefined) headers["Content-Type"] = "application/json";
  if (opts.token) headers["Authorization"] = `Bearer ${opts.token}`;

  const res = await fetch(`${API_URL}${path}`, {
    method: opts.method ?? (opts.body !== undefined ? "POST" : "GET"),
    headers,
    body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
    credentials: "include",
  });

  if (!res.ok) throw await apiError(res);
  return (await res.json()) as T;
}

async function apiError(res: Response): Promise<ApiError> {
  let code = "internal";
  try {
    const data = (await res.json()) as { error?: string };
    if (data.error) code = data.error;
  } catch {
    // non-JSON error body; keep generic code
  }
  return new ApiError(res.status, code);
}

// Raw binary upload (avatar): the file's bytes are the request body.
export async function apiUpload<T>(path: string, token: string, file: File): Promise<T> {
  const res = await fetch(`${API_URL}${path}`, {
    method: "POST",
    headers: {
      "Content-Type": file.type,
      "X-Requested-With": "XMLHttpRequest",
      Authorization: `Bearer ${token}`,
    },
    body: file,
    credentials: "include",
  });
  if (!res.ok) throw await apiError(res);
  return (await res.json()) as T;
}

export const api = {
  register(body: { email: string; password: string; display_name: string }) {
    return apiRequest<{ message: string }>("/v1/auth/register", { body });
  },
  login(identifier: string, password: string) {
    return apiRequest<LoginResponse>("/v1/auth/login", {
      body: { identifier, password },
    });
  },
  refresh() {
    return apiRequest<{ access_token: string; token_type: string; expires_in: number }>(
      "/v1/auth/refresh",
      { method: "POST" },
    );
  },
  logout() {
    return apiRequest<{ message: string }>("/v1/auth/logout", { method: "POST" });
  },
  verifyEmail(token: string) {
    return apiRequest<{ message: string }>("/v1/auth/verify-email", { body: { token } });
  },
  requestPasswordReset(email: string) {
    return apiRequest<{ message: string }>("/v1/auth/request-password-reset", {
      body: { email },
    });
  },
  resetPassword(token: string, password: string) {
    return apiRequest<{ message: string }>("/v1/auth/reset-password", {
      body: { token, password },
    });
  },
  me(token: string) {
    return apiRequest<User>("/v1/me", { token });
  },
  updateMe(
    token: string,
    body: { display_name?: string; show_presence?: boolean },
  ) {
    return apiRequest<User>("/v1/me", { method: "PATCH", token, body });
  },
  setUsername(token: string, username: string) {
    return apiRequest<{ username: string }>("/v1/me/username", {
      method: "POST",
      token,
      body: { username },
    });
  },
  uploadAvatar(token: string, file: File) {
    return apiUpload<User>("/v1/me/avatar", token, file);
  },
  avatarUrl(token: string, userId: string) {
    return apiRequest<{ url: string; version: number }>(
      `/v1/users/${userId}/avatar`,
      { token },
    );
  },
};
