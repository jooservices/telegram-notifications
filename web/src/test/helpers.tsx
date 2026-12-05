import { render } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { vi } from "vitest";
import { AppRoutes, Providers } from "../App";

export type Reply = unknown;
// A function handler receives the parsed request body; anything else is the reply itself.
export type Handler = ((body: unknown) => Reply) | Record<string, unknown> | unknown[];

export interface Call { method: string; path: string; body: unknown; headers: Record<string, string> }

/** Replaces fetch with routes keyed "METHOD /path"; anything unknown answers 404 so a missing route fails loudly. */
export function mockApi(routes: Record<string, Handler>) {
  const calls: Call[] = [];
  const fetchMock = vi.fn(async (path: string, init?: RequestInit) => {
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, path, body, headers: (init?.headers ?? {}) as Record<string, string> });
    const handler = routes[`${method} ${path}`];
    if (handler === undefined) return new Response(JSON.stringify({ error: `no route ${method} ${path}` }), { status: 404 });
    const reply = typeof handler === "function" ? (handler as (b: unknown) => Reply)(body) : handler;
    const explicit = typeof reply === "object" && reply !== null && typeof (reply as { status?: unknown }).status === "number";
    const status = explicit ? (reply as { status: number }).status : 200;
    const payload = explicit ? (reply as { body?: unknown }).body : reply;
    const headers = explicit ? (reply as { headers?: Record<string, string> }).headers : undefined;
    return new Response(payload === undefined ? null : JSON.stringify(payload), { status, headers });
  });
  vi.stubGlobal("fetch", fetchMock);
  return { calls, fetchMock };
}

export const admin = { "GET /v1/auth/me": { username: "admin" } };

export function renderRoute(path: string) {
  return render(<Providers><MemoryRouter initialEntries={[path]}><AppRoutes /></MemoryRouter></Providers>);
}

export const dashboard = {
  producers: { total: 3, active: 2, disabled: 1 }, bots: { total: 1, active: 1, disabled: 0 }, destinations: { total: 2, active: 1, disabled: 1 },
  queue: { pending: 5, max: 100 },
  deliveries: Array.from({ length: 24 }, (_, i) => ({ hour: `2026-12-02T${String(i).padStart(2, "0")}:00:00Z`, delivered: i % 3, failed: i === 5 ? 1 : 0, uncertain: 0 })),
  totals: { delivered: 16, failed: 1, uncertain: 2 },
  attention: [{ kind: "destination_disabled", subject: "ops", detail: "Channel is disabled" }, { kind: "quota_high", subject: "crawler", detail: "Used 19 of 20" }, { kind: "other", subject: "x" }],
};

/** Clicks every sortable header of one table twice, so each column's sort accessor runs in both directions. */
export async function sortEveryColumn(table: HTMLElement) {
  const { within } = await import("@testing-library/react");
  const userEvent = (await import("@testing-library/user-event")).default;
  const headers = within(table).getAllByRole("columnheader");
  let sorted = 0;
  for (const header of headers) {
    const button = within(header).queryByRole("button");
    if (button) {
      await userEvent.click(button);
      await userEvent.click(button);
      sorted++;
    }
  }
  return sorted;
}
