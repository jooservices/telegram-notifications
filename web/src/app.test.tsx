import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { sessionExpired } from "./api/client";
import { admin, dashboard, mockApi, renderRoute } from "./test/helpers";
import { audit } from "./test/fixtures";

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); });

const desktop = () => vi.stubGlobal("matchMedia", (query: string) => ({ matches: true, media: query, addEventListener: () => undefined, removeEventListener: () => undefined, addListener: () => undefined, removeListener: () => undefined }));
const anonymous = { "GET /v1/auth/me": { status: 401, body: { error: "sign-in required" } } };
const home = { "GET /v1/operator/dashboard": dashboard, "GET /v1/operator/audit?limit=100": audit };

describe("authentication", () => {
  it("sends an anonymous visitor to the login page", async () => {
    mockApi(anonymous);
    renderRoute("/producers");
    expect(await screen.findByRole("heading", { name: "Notification Console" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in" })).toBeInTheDocument();
  });

  it("signs in and shows the dashboard, or the server's reason when it fails", async () => {
    let attempts = 0;
    mockApi({
      ...anonymous, ...home,
      "POST /v1/auth/login": (body) => (++attempts === 1 ? { status: 401, body: { error: "invalid username or password" } } : body),
    });
    renderRoute("/login");
    await userEvent.type(await screen.findByLabelText(/Username/), "admin");
    await userEvent.type(screen.getByLabelText(/Password/), "wrong");
    await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByText("invalid username or password")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("heading", { name: "Dashboard" })).toBeInTheDocument();
  });

  it("tells the user how long to wait when the account is locked", async () => {
    mockApi({ ...anonymous, "POST /v1/auth/login": { status: 429, body: { error: "locked" }, headers: { "Retry-After": "42" } } });
    renderRoute("/login");
    await userEvent.type(await screen.findByLabelText(/Username/), "admin");
    await userEvent.type(screen.getByLabelText(/Password/), "x");
    await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByText("Too many attempts. Try again in 42 seconds.")).toBeInTheDocument();
  });

  it("falls back to 60 seconds when the server gives no wait", async () => {
    mockApi({ ...anonymous, "POST /v1/auth/login": { status: 429, body: { error: "locked" } } });
    renderRoute("/login");
    await userEvent.type(await screen.findByLabelText(/Username/), "admin");
    await userEvent.type(screen.getByLabelText(/Password/), "x");
    await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByText("Too many attempts. Try again in 60 seconds.")).toBeInTheDocument();
  });

  it("does not show the login page to a signed-in user", async () => {
    mockApi({ ...admin, ...home });
    renderRoute("/login");
    expect(await screen.findByRole("heading", { name: "Dashboard" })).toBeInTheDocument();
  });

  it("signs out and returns to the login page", async () => {
    desktop();
    const { calls } = mockApi({ ...admin, ...home, "POST /v1/auth/logout": { status: "signed_out" } });
    renderRoute("/");
    await userEvent.click(await screen.findByRole("button", { name: "Sign out" }));
    expect(await screen.findByRole("button", { name: "Sign in" })).toBeInTheDocument();
    expect(calls.some((c) => c.path === "/v1/auth/logout")).toBe(true);
  });

  it("leaves the console even when the sign-out call fails because the session already ended", async () => {
    desktop();
    mockApi({ ...admin, ...home, "POST /v1/auth/logout": { status: 401, body: { error: "sign-in required" } } });
    renderRoute("/");
    await userEvent.click(await screen.findByRole("button", { name: "Sign out" }));
    expect(await screen.findByRole("button", { name: "Sign in" })).toBeInTheDocument();
  });

  it("keeps the person signed in and says so when sign-out fails for another reason", async () => {
    desktop();
    mockApi({ ...admin, ...home, "POST /v1/auth/logout": { status: 500, body: { error: "revocation failed" } } });
    renderRoute("/");
    await userEvent.click(await screen.findByRole("button", { name: "Sign out" }));
    expect(await screen.findByText(/Signing out failed: revocation failed. You are still signed in./)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign out" })).toBeInTheDocument();
  });

  it("returns to the login page when the session expires while working", async () => {
    mockApi({ ...admin, ...home });
    renderRoute("/");
    await screen.findByRole("heading", { name: "Dashboard" });
    act(() => { window.dispatchEvent(new Event(sessionExpired)); });
    expect(await screen.findByRole("button", { name: "Sign in" })).toBeInTheDocument();
  });
});

describe("layout", () => {
  it("shows the permanent navigation on a wide screen and moves between pages", async () => {
    desktop();
    mockApi({ ...admin, ...home, "GET /v1/operator/bots": [] });
    renderRoute("/");
    await userEvent.click(await screen.findByRole("link", { name: "Bots" }));
    expect(await screen.findByRole("heading", { name: "Bots" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "admin" })).toBeInTheDocument();
  });

  it("closes the phone menu with Escape", async () => {
    mockApi({ ...admin, ...home });
    renderRoute("/");
    await userEvent.click(await screen.findByRole("button", { name: "Open menu" }));
    expect(await screen.findByRole("link", { name: "Access grants" })).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("link", { name: "Access grants" })).toBeNull());
  });

  it("opens the menu on a phone and closes it after choosing a page", async () => {
    mockApi({ ...admin, ...home, "GET /v1/operator/bots": [] });
    renderRoute("/");
    await userEvent.click(await screen.findByRole("button", { name: "Open menu" }));
    await userEvent.click(await screen.findByRole("link", { name: "Bots" }));
    expect(await screen.findByRole("heading", { name: "Bots" })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("link", { name: "Access grants" })).toBeNull());
  });
});

describe("application shell", () => {
  it("renders the whole application with the browser router", async () => {
    mockApi(anonymous);
    const { App } = await import("./App");
    const { render } = await import("@testing-library/react");
    window.history.pushState({}, "", "/login");
    render(<App />);
    expect(await screen.findByRole("button", { name: "Sign in" })).toBeInTheDocument();
  });

  it("ignores the sign-in check when the page is left before it answers", async () => {
    let answer: () => void = () => undefined;
    vi.stubGlobal("fetch", vi.fn(() => new Promise<Response>((resolve) => { answer = () => resolve(new Response("{}", { status: 401 })); })));
    const { unmount } = renderRoute("/");
    unmount();
    await act(async () => { answer(); });
  });

  it("refuses to use notifications outside their provider", async () => {
    const { useNotify } = await import("./components/Notify");
    const { renderHook } = await import("@testing-library/react");
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    expect(() => renderHook(() => useNotify())).toThrow("useNotify needs NotifyProvider");
  });

  it("refuses to use authentication outside its provider", async () => {
    const { useAuth } = await import("./auth/AuthContext");
    const { renderHook } = await import("@testing-library/react");
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    expect(() => renderHook(() => useAuth())).toThrow("useAuth needs AuthProvider");
  });
});
