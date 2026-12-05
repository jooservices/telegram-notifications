// The only place that talks to the network. Every call sends the session cookie and the CSRF header.
export class ApiError extends Error {
  constructor(readonly status: number, message: string, readonly retryAfter?: number) {
    super(message);
  }
}

export const sessionExpired = "console:session-expired";

export async function request<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const headers: Record<string, string> = { "X-Requested-With": "jootn-console" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const response = await fetch(path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: "same-origin",
    signal,
  });
  const text = await response.text();
  let data: unknown;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    data = undefined; // a gateway page is not JSON; the status code still tells the story
  }
  if (!response.ok) {
    const message = typeof data === "object" && data !== null && "error" in data ? String((data as { error: unknown }).error) : `Request failed (${response.status})`;
    if (response.status === 401 && !path.startsWith("/v1/auth/")) window.dispatchEvent(new Event(sessionExpired));
    const retry = response.headers.get("Retry-After");
    throw new ApiError(response.status, message, retry ? Number(retry) : undefined);
  }
  return data as T;
}

export const get = <T>(path: string, signal?: AbortSignal) => request<T>("GET", path, undefined, signal);
export const post = <T>(path: string, body?: unknown) => request<T>("POST", path, body);
export const put = <T>(path: string, body: unknown) => request<T>("PUT", path, body);

export function messageOf(error: unknown): string {
  return error instanceof Error ? error.message : "Something went wrong";
}
