import { renderHook, waitFor, act } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, get, messageOf, post, put, request, sessionExpired } from "./api/client";
import { api } from "./api/endpoints";
import { useResource } from "./api/useResource";
import { mockApi } from "./test/helpers";
import { formatCount, formatTime } from "./components/format";

afterEach(() => vi.unstubAllGlobals());

describe("request", () => {
  it("sends the session cookie, the CSRF header and a JSON body", async () => {
    const { calls, fetchMock } = mockApi({ "POST /v1/x": { ok: true } });
    await expect(post("/v1/x", { a: 1 })).resolves.toEqual({ ok: true });
    expect(calls[0].headers).toMatchObject({ "X-Requested-With": "jootn-console", "Content-Type": "application/json" });
    expect(fetchMock.mock.calls[0][1]).toMatchObject({ credentials: "same-origin", body: '{"a":1}' });
  });

  it("omits the body and content type when there is none", async () => {
    const { calls } = mockApi({ "GET /v1/x": { v: 1 }, "PUT /v1/x": { v: 2 }, "POST /v1/empty": { status: 200 } });
    await get("/v1/x");
    await put("/v1/x", { a: 1 });
    await expect(post("/v1/empty")).resolves.toBeUndefined();
    expect(calls[0].headers["Content-Type"]).toBeUndefined();
    expect(calls[1].headers["Content-Type"]).toBe("application/json");
  });

  it("turns an error response into ApiError with the server message and Retry-After", async () => {
    mockApi({ "POST /v1/y": { status: 429, body: { error: "slow down" }, headers: { "Retry-After": "30" } }, "GET /v1/z": { status: 500, body: "plain" } });
    const failure = await request("POST", "/v1/y").catch((e: unknown) => e);
    expect(failure).toBeInstanceOf(ApiError);
    expect(failure).toMatchObject({ status: 429, message: "slow down", retryAfter: 30 });
    await expect(get("/v1/z")).rejects.toMatchObject({ status: 500, message: "Request failed (500)", retryAfter: undefined });
  });

  it("keeps the status when a gateway answers with a page instead of JSON", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("<html>bad gateway</html>", { status: 502 })));
    await expect(get("/v1/operator/x")).rejects.toMatchObject({ status: 502, message: "Request failed (502)" });
  });

  it("announces an expired session for operator calls but not for sign-in calls", async () => {
    mockApi({ "GET /v1/operator/a": { status: 401, body: { error: "no" } }, "GET /v1/auth/me": { status: 401, body: { error: "no" } } });
    const listener = vi.fn();
    window.addEventListener(sessionExpired, listener);
    await get("/v1/operator/a").catch(() => undefined);
    await get("/v1/auth/me").catch(() => undefined);
    window.removeEventListener(sessionExpired, listener);
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it("tells a wrong current password from an expired session when the password is changed", async () => {
    let message = "invalid username or password";
    mockApi({ "POST /v1/auth/password": () => ({ status: 401, body: { error: message } }), "POST /v1/auth/login": { status: 401, body: { error: "sign-in required" } } });
    const listener = vi.fn();
    window.addEventListener(sessionExpired, listener);
    await post("/v1/auth/password", {}).catch(() => undefined);
    expect(listener).not.toHaveBeenCalled();
    message = "sign-in required";
    await post("/v1/auth/password", {}).catch(() => undefined);
    expect(listener).toHaveBeenCalledTimes(1);
    await post("/v1/auth/login", {}).catch(() => undefined);
    window.removeEventListener(sessionExpired, listener);
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it("describes unknown errors", () => {
    expect(messageOf(new Error("boom"))).toBe("boom");
    expect(messageOf("x")).toBe("Something went wrong");
  });
});

describe("endpoints", () => {
  it("builds every path and body the console uses", async () => {
    const { calls } = mockApi(new Proxy({}, { get: () => ({ ok: 1 }), has: () => true }) as Record<string, never>);
    const id = "11111111-1111-1111-1111-111111111111";
    await Promise.all([
      api.me(), api.login("u", "p"), api.logout(), api.changePassword("a", "b"), api.dashboard(), api.producers(), api.createProducer("n"),
      api.disableProducer(id), api.setRetention(id, 1, 2), api.keys(id), api.issueKey(id), api.revokeKey(id, "k"), api.bots(), api.addBot("t"),
      api.rotateBot(id, "t"), api.disableBot(id), api.destinations(), api.addDestination("b", "c", "n"), api.validateDestination(id),
      api.disableDestination(id), api.grants(), api.grant("p", "d"), api.revokeGrant(id), api.limits(), api.limitDefaults(),
      api.setLimitDefaults({ rate_per_minute: 1, burst: 1, daily_quota: null }), api.setLimits(id, { rate_per_minute: 1, burst: 1, daily_quota: 5 }),
      api.audit(""), api.audit("a b"),
    ]);
    const seen = calls.map((c) => `${c.method} ${c.path}`);
    expect(seen).toContain("GET /v1/operator/audit?limit=100");
    expect(seen).toContain("GET /v1/operator/audit?limit=100&action=a%20b");
    expect(seen).toContain(`POST /v1/operator/producers/${id}/keys/k/revoke`);
    expect(calls.find((c) => c.path === "/v1/auth/password")?.body).toEqual({ current_password: "a", new_password: "b" });
    expect(calls).toHaveLength(29);
  });
});

describe("useResource", () => {
  it("loads, reloads and reports failures", async () => {
    let calls = 0;
    const load = vi.fn(async () => { calls++; if (calls === 2) throw new Error("down"); return calls; });
    const { result } = renderHook(() => useResource(load, []));
    await waitFor(() => expect(result.current.data).toBe(1));
    act(() => result.current.reload());
    await waitFor(() => expect(result.current.error).toBe("down"));
    act(() => result.current.reload());
    await waitFor(() => expect(result.current.data).toBe(3));
    expect(result.current.error).toBeNull();
  });

  it("ignores an answer that arrives after the inputs changed or the component left", async () => {
    let release: (v: string) => void = () => undefined;
    const slow = vi.fn((signal: AbortSignal) => new Promise<string>((resolve, reject) => { release = resolve; signal.addEventListener("abort", () => reject(new Error("aborted"))); }));
    const { result, unmount } = renderHook(() => useResource(slow, []));
    unmount();
    act(() => release("late"));
    expect(result.current.data).toBeUndefined();
    expect(result.current.error).toBeNull();
  });

  it("drops an answer that resolves after the request was cancelled", async () => {
    let release: (v: string) => void = () => undefined;
    const stubborn = vi.fn(() => new Promise<string>((resolve) => { release = resolve; }));
    const { result, unmount } = renderHook(() => useResource(stubborn, []));
    unmount();
    await act(async () => { release("late"); });
    expect(result.current.data).toBeUndefined();
  });
});

describe("format", () => {
  it("formats times and counts", () => {
    expect(formatTime(undefined)).toBe("never");
    expect(formatTime(null)).toBe("never");
    expect(formatTime("2026-12-02T10:42:08Z")).toMatch(/Dec/);
    expect(formatCount(12345)).toBe("12,345");
  });
});
