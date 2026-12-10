import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { admin, dashboard, mockApi, renderRoute, sortEveryColumn } from "./test/helpers";
import { audit, bots, destinations, grants, keys, limits, producers } from "./test/fixtures";

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); });
const desktop = () => vi.stubGlobal("matchMedia", (query: string) => ({ matches: true, media: query, addEventListener: () => undefined, removeEventListener: () => undefined, addListener: () => undefined, removeListener: () => undefined }));
const ok = { status: "ok" };
const rowOf = (text: string | RegExp) => screen.getAllByText(text)[0].closest("tr") as HTMLElement;
const dialogsClosed = () => waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

describe("dashboard", () => {
  it("shows counts, the queue, deliveries, attention items and recent audit", async () => {
    mockApi({ ...admin, "GET /v1/operator/dashboard": dashboard, "GET /v1/operator/audit?limit=100": audit });
    renderRoute("/");
    expect(await screen.findByText("Deliveries, last 24 hours")).toBeInTheDocument();
    expect(screen.getByText("2 active, 1 disabled")).toBeInTheDocument();
    expect(screen.getByText("of 100 pending allowed")).toBeInTheDocument();
    expect(screen.getByText("Delivered 16")).toBeInTheDocument();
    expect(screen.getByText("ops")).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "Open" })[0]).toHaveAttribute("href", "/channels");
    expect(screen.getAllByRole("link", { name: "Open" })[1]).toHaveAttribute("href", "/limits");
    expect(screen.getAllByRole("link", { name: "Open" })[2]).toHaveAttribute("href", "/");
    expect(await screen.findByText(/issued · producer_key/)).toBeInTheDocument();
    expect(screen.getByRole("img", { name: /Deliveries per hour/ })).toBeInTheDocument();
  });

  it("says when nothing needs attention and when there is no audit yet", async () => {
    mockApi({ ...admin, "GET /v1/operator/dashboard": { ...dashboard, attention: [], deliveries: [] }, "GET /v1/operator/audit?limit=100": [] });
    renderRoute("/");
    expect(await screen.findByText("Nothing needs attention.")).toBeInTheDocument();
    expect(await screen.findByText("No audit entries yet.")).toBeInTheDocument();
  });

  it("shows the error and retries", async () => {
    let fail = true;
    mockApi({ ...admin, "GET /v1/operator/dashboard": () => (fail ? { status: 500, body: { error: "down" } } : dashboard), "GET /v1/operator/audit?limit=100": [] });
    renderRoute("/");
    expect(await screen.findByText("down")).toBeInTheDocument();
    fail = false;
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("Deliveries, last 24 hours")).toBeInTheDocument();
  });
});

describe("failures of secondary requests are shown", () => {
  it("dashboard: the recent audit", async () => {
    mockApi({ ...admin, "GET /v1/operator/dashboard": dashboard, "GET /v1/operator/audit?limit=100": { status: 500, body: { error: "audit down" } } });
    renderRoute("/");
    expect(await screen.findByText("audit down")).toBeInTheDocument();
  });

  it("channels: the bot list", async () => {
    desktop();
    mockApi({ ...admin, "GET /v1/operator/destinations": [destinations[0]], "GET /v1/operator/bots": { status: 500, body: { error: "bots down" } } });
    renderRoute("/channels");
    expect(await screen.findByText("Bots could not be loaded: bots down")).toBeInTheDocument();
  });

  it("channels: a filter that matches nothing has its own message", async () => {
    desktop();
    mockApi({ ...admin, "GET /v1/operator/destinations": [destinations[0]], "GET /v1/operator/bots": bots });
    renderRoute("/channels");
    await userEvent.click(await screen.findByRole("combobox", { name: "Bot" }));
    await userEvent.click(await screen.findByRole("option", { name: "@beta" }));
    expect(await screen.findByText("No channels for this bot")).toBeInTheDocument();
  });

  it("grants: producers and channels", async () => {
    mockApi({ ...admin, "GET /v1/operator/grants": grants, "GET /v1/operator/producers": { status: 500, body: { error: "producers down" } }, "GET /v1/operator/destinations": { status: 500, body: { error: "channels down" } } });
    renderRoute("/grants");
    expect(await screen.findByText("Producers could not be loaded: producers down")).toBeInTheDocument();
    expect(screen.getByText("Channels could not be loaded: channels down")).toBeInTheDocument();
  });

  it("limits: the defaults", async () => {
    mockApi({ ...admin, "GET /v1/operator/limits": limits, "GET /v1/operator/limits/defaults": { status: 500, body: { error: "defaults down" } } });
    renderRoute("/limits");
    expect(await screen.findByText("defaults down")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Edit defaults" })).toBeDisabled();
  });

  it("producers: a grant that cannot be revoked", async () => {
    mockApi({ ...admin, "GET /v1/operator/producers": producers, "GET /v1/operator/producers/p1/keys": keys, "GET /v1/operator/grants": grants, "POST /v1/operator/grants/g1/revoke": { status: 409, body: { error: "grant changed" } } });
    renderRoute("/producers");
    await userEvent.click(await screen.findByText("speedtest"));
    await userEvent.click(screen.getByRole("tab", { name: "Grants" }));
    await userEvent.click((await screen.findAllByRole("button", { name: "Revoke" }))[0]);
    expect(await screen.findByText("grant changed")).toBeInTheDocument();
  });
});

describe("profile", () => {
  async function open(extra = {}) {
    desktop();
    const mock = mockApi({ ...admin, "GET /v1/operator/dashboard": dashboard, "GET /v1/operator/audit?limit=100": [], ...extra });
    renderRoute("/profile");
    await screen.findByRole("heading", { name: "Profile" });
    return mock;
  }
  const fill = async (current: string, next: string, again: string) => {
    await userEvent.type(screen.getByLabelText(/Current password/), current);
    await userEvent.type(screen.getByLabelText(/^New password/), next);
    await userEvent.type(screen.getByLabelText(/Repeat new password/), again);
    await userEvent.click(screen.getByRole("button", { name: "Change password" }));
  };

  it("checks the new password before calling the server", async () => {
    const { calls } = await open();
    await fill("old", "short", "short");
    expect(await screen.findByText("The new password needs at least 12 characters.")).toBeInTheDocument();
    await userEvent.clear(screen.getByLabelText(/^New password/));
    await userEvent.clear(screen.getByLabelText(/Repeat new password/));
    await userEvent.type(screen.getByLabelText(/^New password/), "a long enough password");
    await userEvent.type(screen.getByLabelText(/Repeat new password/), "another long password");
    await userEvent.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByText("The new passwords do not match.")).toBeInTheDocument();
    expect(calls.some((c) => c.path === "/v1/auth/password")).toBe(false);
  });

  it("changes the password, clears the form and tells the user", async () => {
    const { calls } = await open({ "POST /v1/auth/password": { status: "password_changed" } });
    expect(screen.getByLabelText("Username")).toHaveValue("admin");
    await fill("old password!!", "a long enough password", "a long enough password");
    expect(await screen.findByText(/Password changed/)).toBeInTheDocument();
    expect(calls.find((c) => c.path === "/v1/auth/password")?.body).toEqual({ current_password: "old password!!", new_password: "a long enough password" });
    expect(screen.getByLabelText(/Current password/)).toHaveValue("");
  });

  it("shows the server's reason when the change is refused", async () => {
    await open({ "POST /v1/auth/password": { status: 401, body: { error: "invalid username or password" } } });
    await fill("wrong", "a long enough password", "a long enough password");
    expect(await screen.findByText("invalid username or password")).toBeInTheDocument();
  });
});

describe("audit", () => {
  it("lists entries newest first and filters by action through the server", async () => {
    desktop();
    const { calls } = mockApi({ ...admin, "GET /v1/operator/audit?limit=100": audit, "GET /v1/operator/audit?limit=100&action=issued": [audit[0]] });
    renderRoute("/audit");
    expect(await screen.findByText("limits updated")).toBeInTheDocument();
    expect(screen.getByText("user:admin")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("combobox", { name: /Action/ }));
    await userEvent.click(screen.getByRole("option", { name: "issued" }));
    await waitFor(() => expect(screen.queryByText("limits updated")).toBeNull());
    expect(calls.some((c) => c.path.endsWith("action=issued"))).toBe(true);
  });

  it("explains an empty log", async () => {
    mockApi({ ...admin, "GET /v1/operator/audit?limit=100": [] });
    renderRoute("/audit");
    expect(await screen.findByText("No audit entries")).toBeInTheDocument();
  });
});

describe("bots", () => {
  it("adds a bot with its token, never showing the token afterwards", async () => {
    desktop();
    let list = bots;
    const { calls } = mockApi({ ...admin, "GET /v1/operator/bots": () => list, "POST /v1/operator/bots": (body) => { list = [...bots, { id: "b3", telegram_id: 3, username: "gamma", status: "active", version: 1 }]; return body; } });
    renderRoute("/bots");
    await screen.findByText("@alpha");
    await userEvent.click(screen.getByRole("button", { name: "Add bot" }));
    await userEvent.type(screen.getByLabelText(/Bot token/), "42:secret-token");
    await userEvent.click(screen.getByRole("button", { name: "Validate and save" }));
    expect(await screen.findByText("@gamma")).toBeInTheDocument();
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({ token: "42:secret-token" });
    expect(document.body).not.toHaveTextContent("secret-token");
  });

  it("rotates a token and disables a bot", async () => {
    desktop();
    const { calls } = mockApi({ ...admin, "GET /v1/operator/bots": bots, "POST /v1/operator/bots/b1/rotate": ok, "POST /v1/operator/bots/b1/disable": ok });
    renderRoute("/bots");
    await screen.findByText("@alpha");
    await userEvent.click(within(rowOf("@alpha")).getByRole("button", { name: "Rotate token" }));
    await userEvent.type(screen.getByLabelText(/New bot token/), "43:new");
    await userEvent.click(screen.getByRole("button", { name: "Rotate token" }));
    await waitFor(() => expect(calls.some((c) => c.path.endsWith("/rotate"))).toBe(true));
    expect(await screen.findByText(/Token rotated/)).toBeInTheDocument();
    await dialogsClosed();
    await userEvent.click(within(rowOf("@alpha")).getByRole("button", { name: "Disable" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Disable bot" }));
    await waitFor(() => expect(calls.some((c) => c.path.endsWith("/disable"))).toBe(true));
    await dialogsClosed();
    expect(within(rowOf("@beta")).getByRole("button", { name: "Disable" })).toBeDisabled();
  });

  it("shows the server's reason when a token is rejected", async () => {
    mockApi({ ...admin, "GET /v1/operator/bots": [], "POST /v1/operator/bots": { status: 422, body: { error: "invalid bot credential" } } });
    renderRoute("/bots");
    await userEvent.click(await screen.findByRole("button", { name: "Add bot" }));
    await userEvent.type(screen.getByLabelText(/Bot token/), "bad");
    await userEvent.click(screen.getByRole("button", { name: "Validate and save" }));
    expect(await screen.findByText("invalid bot credential")).toBeInTheDocument();
  });
});

describe("channels", () => {
  it("lists channels, filters by bot, and adds one with an optional name", async () => {
    desktop();
    const { calls } = mockApi({ ...admin, "GET /v1/operator/destinations": destinations, "GET /v1/operator/bots": bots, "POST /v1/operator/destinations": (b) => b });
    renderRoute("/channels");
    expect(await screen.findByText("ops")).toBeInTheDocument();
    expect(screen.getAllByText("@room").length).toBeGreaterThan(0);
    await userEvent.click(screen.getByRole("combobox", { name: "Bot" }));
    await userEvent.click(await screen.findByRole("option", { name: "@beta" }));
    await waitFor(() => expect(screen.queryByText("ops")).toBeNull());
    await userEvent.click(screen.getByRole("combobox", { name: "Bot" }));
    await userEvent.click(await screen.findByRole("option", { name: "All bots" }));
    await userEvent.click(screen.getByRole("button", { name: "Add channel" }));
    const drawer = await screen.findByRole("dialog", { name: "Add channel" });
    await userEvent.click(within(drawer).getByRole("combobox"));
    await userEvent.click(await screen.findByRole("option", { name: "@alpha" }));
    await userEvent.type(within(drawer).getByLabelText(/Chat ID/), "-1001");
    await userEvent.type(within(drawer).getByLabelText(/Name/), "alerts");
    await userEvent.click(within(drawer).getByRole("button", { name: "Validate and save" }));
    await waitFor(() => expect(calls.find((c) => c.method === "POST")?.body).toEqual({ bot_id: "b1", chat_id: "-1001", name: "alerts" }));
  });

  it("validates and disables a channel, reporting a failed validation", async () => {
    desktop();
    let valid = false;
    const { calls } = mockApi({
      ...admin, "GET /v1/operator/destinations": destinations, "GET /v1/operator/bots": bots,
      "POST /v1/operator/destinations/d1/validate": () => (valid ? destinations[0] : { status: 422, body: { error: "invalid destination" } }),
      "POST /v1/operator/destinations/d1/disable": ok,
    });
    renderRoute("/channels");
    await screen.findByText("ops");
    await userEvent.click(within(rowOf("ops")).getByRole("button", { name: "Validate" }));
    expect(await screen.findByText("invalid destination")).toBeInTheDocument();
    valid = true;
    await userEvent.click(within(rowOf("ops")).getByRole("button", { name: "Validate" }));
    expect(await screen.findByText("Channel validated")).toBeInTheDocument();
    await userEvent.click(within(rowOf("ops")).getByRole("button", { name: "Disable" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Disable channel" }));
    await waitFor(() => expect(calls.some((c) => c.path.endsWith("/d1/disable"))).toBe(true));
    await dialogsClosed();
  });

  it("explains that a bot comes first", async () => {
    mockApi({ ...admin, "GET /v1/operator/destinations": [], "GET /v1/operator/bots": [] });
    renderRoute("/channels");
    expect(await screen.findByText("No channels yet")).toBeInTheDocument();
  });

  it("reports a validation that fails without a message object", async () => {
    mockApi({ ...admin, "GET /v1/operator/destinations": destinations, "GET /v1/operator/bots": bots });
    vi.stubGlobal("fetch", vi.fn(async (path: string, init?: RequestInit) => {
      if (init?.method === "POST") throw "network down";
      return new Response(JSON.stringify(path.endsWith("bots") ? bots : path.includes("destinations") ? destinations : { username: "admin" }));
    }));
    renderRoute("/channels");
    await screen.findByText("ops");
    await userEvent.click(within(rowOf("ops")).getByRole("button", { name: "Validate" }));
    expect(await screen.findByText("Validation failed")).toBeInTheDocument();
  });
});

describe("grants", () => {
  it("lists grants, grants again, creates one and revokes one", async () => {
    desktop();
    const { calls } = mockApi({
      ...admin, "GET /v1/operator/grants": grants, "GET /v1/operator/producers": producers, "GET /v1/operator/destinations": destinations,
      "POST /v1/operator/grants": (b) => b, "POST /v1/operator/grants/g1/revoke": ok,
    });
    renderRoute("/grants");
    await screen.findAllByText("speedtest");
    await userEvent.click(screen.getByRole("button", { name: "Grant again" }));
    await waitFor(() => expect(calls.find((c) => c.method === "POST")?.body).toEqual({ producer_id: "p1", destination_id: "d2" }));
    await userEvent.click(screen.getByRole("button", { name: "New grant" }));
    const drawer = await screen.findByRole("dialog", { name: "New grant" });
    await userEvent.click(within(drawer).getAllByRole("combobox")[0]);
    await userEvent.click(await screen.findByRole("option", { name: "speedtest" }));
    await userEvent.click(within(drawer).getAllByRole("combobox")[1]);
    await userEvent.click(await screen.findByRole("option", { name: /ops/ }));
    await userEvent.click(within(drawer).getByRole("button", { name: "Grant access" }));
    await waitFor(() => expect(calls.filter((c) => c.method === "POST" && c.path === "/v1/operator/grants")).toHaveLength(2));
    await dialogsClosed();
    await userEvent.click(within(rowOf("ops")).getByRole("button", { name: "Revoke" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Revoke access" }));
    await waitFor(() => expect(calls.some((c) => c.path === "/v1/operator/grants/g1/revoke")).toBe(true));
  });

  it("reports a refused grant and shows the empty state", async () => {
    mockApi({ ...admin, "GET /v1/operator/grants": [grants[1]], "GET /v1/operator/producers": [], "GET /v1/operator/destinations": [], "POST /v1/operator/grants": { status: 403, body: { error: "producer is not granted this destination" } } });
    renderRoute("/grants");
    await userEvent.click(await screen.findByRole("button", { name: "Grant again" }));
    expect(await screen.findByText(/not granted/)).toBeInTheDocument();
  });

  it("explains that nothing is granted yet", async () => {
    mockApi({ ...admin, "GET /v1/operator/grants": [], "GET /v1/operator/producers": [], "GET /v1/operator/destinations": [] });
    renderRoute("/grants");
    expect(await screen.findByText("No grants yet")).toBeInTheDocument();
  });

  it("reports a refused grant that has no message", async () => {
    mockApi({ ...admin, "GET /v1/operator/grants": [grants[1]], "GET /v1/operator/producers": [], "GET /v1/operator/destinations": [] });
    vi.stubGlobal("fetch", vi.fn(async (path: string, init?: RequestInit) => {
      if (init?.method === "POST") throw "network down";
      return new Response(JSON.stringify(path.includes("grants") ? [grants[1]] : path.includes("auth") ? { username: "admin" } : []));
    }));
    renderRoute("/grants");
    await userEvent.click(await screen.findByRole("button", { name: "Grant again" }));
    expect(await screen.findByText("Grant failed")).toBeInTheDocument();
  });
});

describe("rate limits", () => {
  const routes = () => ({ ...admin, "GET /v1/operator/limits": limits, "GET /v1/operator/limits/defaults": { rate_per_minute: 60, burst: 20, daily_quota: null } });

  it("shows defaults, usage and the policy of each producer", async () => {
    mockApi(routes());
    renderRoute("/limits");
    expect(await screen.findByText("speedtest")).toBeInTheDocument();
    expect(within(rowOf("crawler")).getByText("paused")).toBeInTheDocument();
    expect(within(rowOf("crawler")).getByText("none")).toBeInTheDocument();
    expect(within(rowOf("hot")).getByText("custom")).toBeInTheDocument();
    expect(within(rowOf("speedtest")).getByText("default")).toBeInTheDocument();
    expect(screen.getAllByRole("progressbar")).toHaveLength(2);
    expect(screen.getByText("requests / minute")).toBeInTheDocument();
  });

  it("edits one producer's limits, leaving the daily quota empty for none", async () => {
    const { calls } = mockApi({ ...routes(), "PUT /v1/operator/producers/p1/limits": (b) => b });
    renderRoute("/limits");
    await userEvent.click(within(await screen.findByText("speedtest").then((e) => e.closest("tr") as HTMLElement)).getByRole("button", { name: "Edit" }));
    const drawer = screen.getByRole("dialog", { name: /Edit limits for speedtest/ });
    await userEvent.clear(within(drawer).getByLabelText(/Sustained rate/));
    await userEvent.type(within(drawer).getByLabelText(/Sustained rate/), "6");
    await userEvent.clear(within(drawer).getByLabelText(/Daily quota/));
    await userEvent.click(within(drawer).getByRole("button", { name: "Save limits" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ rate_per_minute: 6, burst: 20, daily_quota: null }));
  });

  it("refuses a blank or malformed field instead of pausing the producer", async () => {
    const { calls } = mockApi({ ...routes(), "PUT /v1/operator/producers/p1/limits": (b) => b });
    renderRoute("/limits");
    await userEvent.click(within(await screen.findByText("speedtest").then((e) => e.closest("tr") as HTMLElement)).getByRole("button", { name: "Edit" }));
    const drawer = screen.getByRole("dialog", { name: /Edit limits for speedtest/ });
    const save = () => userEvent.click(within(drawer).getByRole("button", { name: "Save limits" }));
    const set = async (label: RegExp, value: string) => { await userEvent.clear(within(drawer).getByLabelText(label)); if (value) await userEvent.type(within(drawer).getByLabelText(label), value); };
    await set(/Sustained rate/, "");
    await save();
    expect(await within(drawer).findByText("The rate must be a whole number.")).toBeInTheDocument();
    await set(/Sustained rate/, "1.5");
    await save();
    expect(await within(drawer).findByText("The rate must be a whole number.")).toBeInTheDocument();
    await set(/Sustained rate/, "100001");
    await save();
    expect(await within(drawer).findByText("The rate must be between 0 and 100,000.")).toBeInTheDocument();
    await set(/Sustained rate/, "6");
    await set(/Burst/, "0");
    await save();
    expect(await within(drawer).findByText("The burst must be between 1 and 100,000.")).toBeInTheDocument();
    await set(/Burst/, "2");
    await set(/Daily quota/, "1.5");
    await save();
    expect(await within(drawer).findByText("The daily quota must be a whole number.")).toBeInTheDocument();
    expect(calls.some((c) => c.method === "PUT")).toBe(false);
  });

  it("edits the defaults", async () => {
    const { calls } = mockApi({ ...routes(), "PUT /v1/operator/limits/defaults": (b) => b });
    renderRoute("/limits");
    await userEvent.click(await screen.findByRole("button", { name: "Edit defaults" }));
    await userEvent.clear(screen.getByLabelText(/Daily quota/));
    await userEvent.type(screen.getByLabelText(/Daily quota/), "500");
    await userEvent.click(screen.getByRole("button", { name: "Save limits" }));
    await waitFor(() => expect(calls.find((c) => c.path === "/v1/operator/limits/defaults" && c.method === "PUT")?.body).toEqual({ rate_per_minute: 60, burst: 20, daily_quota: 500 }));
  });

  it("pauses a producer after confirmation, keeping its burst and quota", async () => {
    const { calls } = mockApi({ ...routes(), "PUT /v1/operator/producers/p3/limits": (b) => b });
    renderRoute("/limits");
    await userEvent.click(within(await screen.findByText("hot").then((e) => e.closest("tr") as HTMLElement)).getByRole("button", { name: "Edit" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Pause producer" }));
    await userEvent.click(within(await screen.findByRole("dialog", { name: /Pause hot/ })).getByRole("button", { name: "Pause producer" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ rate_per_minute: 0, burst: 2, daily_quota: 10 }));
  });

  it("shows a server refusal inside the drawer and explains an empty list", async () => {
    mockApi({ ...routes(), "PUT /v1/operator/producers/p1/limits": { status: 422, body: { error: "invalid producer request: burst" } } });
    renderRoute("/limits");
    await userEvent.click(within(await screen.findByText("speedtest").then((e) => e.closest("tr") as HTMLElement)).getByRole("button", { name: "Edit" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Save limits" }));
    expect(await screen.findByText(/invalid producer request/)).toBeInTheDocument();
  });

  it("explains that limits need a producer", async () => {
    mockApi({ ...admin, "GET /v1/operator/limits": [], "GET /v1/operator/limits/defaults": { rate_per_minute: 1, burst: 1, daily_quota: 1 } });
    renderRoute("/limits");
    expect(await screen.findByText("No producers yet")).toBeInTheDocument();
  });
});

describe("producers and keys", () => {
  const routes = () => ({
    ...admin, "GET /v1/operator/producers": producers, "GET /v1/operator/producers/p1/keys": keys, "GET /v1/operator/producers/p2/keys": [],
    "GET /v1/operator/grants": grants,
  });

  it("creates a producer and shows its key once, never again", async () => {
    desktop();
    const { calls } = mockApi({ ...routes(), "POST /v1/operator/producers": { id: "p9", name: "newone", status: "active", api_key: "jtn_one_time_key" } });
    renderRoute("/producers");
    await userEvent.click(await screen.findByRole("button", { name: "New producer" }));
    await userEvent.type(screen.getByLabelText(/Name/), "newone");
    await userEvent.click(screen.getByRole("button", { name: "Create and issue key" }));
    expect(await screen.findByTestId("secret")).toHaveTextContent("jtn_one_time_key");
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({ name: "newone" });
    await userEvent.click(screen.getByRole("button", { name: "I stored it" }));
    await waitFor(() => expect(screen.queryByTestId("secret")).toBeNull());
    expect(document.body).not.toHaveTextContent("jtn_one_time_key");
  });

  it("selects a producer, issues a key and revokes another one", async () => {
    desktop();
    const { calls } = mockApi({
      ...routes(), "POST /v1/operator/producers/p1/keys": { ...keys[0], id: "cccccccc-3333", api_key: "jtn_second" },
      "POST /v1/operator/producers/p1/keys/aaaaaaaa-1111/revoke": ok,
    });
    renderRoute("/producers");
    await userEvent.click(await screen.findByText("speedtest"));
    expect(await screen.findByText("aaaaaaaa")).toBeInTheDocument();
    expect(screen.getByText("bbbbbbbb")).toBeInTheDocument();
    await userEvent.click(screen.getAllByRole("button", { name: "Issue key" })[0]);
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Issue key" }));
    expect(await screen.findByTestId("secret")).toHaveTextContent("jtn_second");
    await userEvent.click(screen.getByRole("button", { name: "I stored it" }));
    await dialogsClosed();
    await userEvent.click(within(rowOf("aaaaaaaa")).getByRole("button", { name: "Revoke" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Revoke key" }));
    await waitFor(() => expect(calls.some((c) => c.path.endsWith("/aaaaaaaa-1111/revoke"))).toBe(true));
    expect(within(rowOf("bbbbbbbb")).queryByRole("button", { name: "Revoke" })).toBeNull();
  });

  it("shows no keys of the previous producer when another one is selected", async () => {
    let release: (v: unknown) => void = () => undefined;
    mockApi({ ...routes(), "GET /v1/operator/producers/p2/keys": () => new Promise((resolve) => { release = resolve; }) as never });
    vi.stubGlobal("fetch", ((original) => vi.fn(async (path: string, init?: RequestInit) => {
      if (path === "/v1/operator/producers/p2/keys") return new Promise<Response>((resolve) => { release = () => resolve(new Response("[]")); });
      return original(path, init);
    }))(globalThis.fetch));
    renderRoute("/producers");
    await userEvent.click(await screen.findByText("speedtest"));
    expect(await screen.findByText("aaaaaaaa")).toBeInTheDocument();
    await userEvent.click(screen.getByText("crawler"));
    expect(screen.queryByText("aaaaaaaa")).toBeNull();
    release([]);
    expect(await screen.findByText("No keys")).toBeInTheDocument();
  });

  it("issues a key from the hint under the key list", async () => {
    mockApi({ ...routes(), "POST /v1/operator/producers/p1/keys": { ...keys[0], api_key: "jtn_hint" } });
    renderRoute("/producers");
    await userEvent.click(await screen.findByText("speedtest"));
    await screen.findByText("aaaaaaaa");
    const hint = screen.getByText(/Raw keys and hashes are never shown/).querySelector("button") as HTMLElement;
    await userEvent.click(hint);
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Issue key" }));
    expect(await screen.findByTestId("secret")).toHaveTextContent("jtn_hint");
  });

  it("disables a producer after confirmation and blocks actions on a disabled one", async () => {
    const { calls } = mockApi({ ...routes(), "POST /v1/operator/producers/p1/disable": ok });
    renderRoute("/producers");
    await userEvent.click(await screen.findByText("speedtest"));
    await userEvent.click(screen.getByRole("button", { name: "Disable producer" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Disable producer" }));
    await waitFor(() => expect(calls.some((c) => c.path.endsWith("/p1/disable"))).toBe(true));
    await dialogsClosed();
    await userEvent.click(screen.getByText("crawler"));
    expect(await screen.findByText("No keys")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Issue key" }).every((b) => b.hasAttribute("disabled"))).toBe(true);
    expect(screen.getByRole("button", { name: "Disable producer" })).toBeDisabled();
  });

  it("shows and revokes grants of the selected producer", async () => {
    const { calls } = mockApi({ ...routes(), "POST /v1/operator/grants/g1/revoke": ok });
    renderRoute("/producers");
    await userEvent.click(await screen.findByText("speedtest"));
    await userEvent.click(screen.getByRole("tab", { name: "Grants" }));
    expect(await screen.findByText("ops")).toBeInTheDocument();
    expect(screen.queryByText("crawler", { selector: "td b" })).toBeInTheDocument();
    await userEvent.click(screen.getAllByRole("button", { name: "Revoke" })[0]);
    await waitFor(() => expect(calls.some((c) => c.path.endsWith("/g1/revoke"))).toBe(true));
  });

  it("saves retention and shows a validation message", async () => {
    let refuse = true;
    const { calls } = mockApi({ ...routes(), "PUT /v1/operator/producers/p1/retention": (b) => (refuse ? { status: 422, body: { error: "invalid producer request" } } : b) });
    renderRoute("/producers");
    await userEvent.click(await screen.findByText("speedtest"));
    await userEvent.click(screen.getByRole("tab", { name: "Retention" }));
    expect(screen.getByLabelText(/Keep message text/)).toHaveValue(30);
    await userEvent.clear(screen.getByLabelText(/Keep message text/));
    await userEvent.type(screen.getByLabelText(/Keep message text/), "100");
    await userEvent.click(screen.getByRole("button", { name: "Save retention" }));
    expect(await screen.findByText("invalid producer request")).toBeInTheDocument();
    refuse = false;
    await userEvent.clear(screen.getByLabelText(/Keep message text/));
    await userEvent.type(screen.getByLabelText(/Keep message text/), "7");
    await userEvent.click(screen.getByRole("button", { name: "Save retention" }));
    expect(await screen.findByText("Retention saved")).toBeInTheDocument();
    expect(calls.filter((c) => c.method === "PUT").at(-1)?.body).toEqual({ text_days: 7, metadata_days: 90 });
  });

  it("shows the error when keys cannot be loaded and explains an empty list", async () => {
    mockApi({ ...admin, "GET /v1/operator/producers": producers, "GET /v1/operator/producers/p1/keys": { status: 500, body: { error: "keys down" } }, "GET /v1/operator/grants": { status: 500, body: { error: "grants down" } } });
    renderRoute("/producers");
    await userEvent.click(await screen.findByText("speedtest"));
    expect(await screen.findByText("keys down")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("tab", { name: "Grants" }));
    expect(await screen.findByText("grants down")).toBeInTheDocument();
  });

  it("explains that there is no producer yet", async () => {
    mockApi({ ...admin, "GET /v1/operator/producers": [] });
    renderRoute("/producers");
    expect(await screen.findByText("No producers yet")).toBeInTheDocument();
  });

  it("reports a retention failure that carries no message", async () => {
    mockApi(routes());
    vi.stubGlobal("fetch", vi.fn(async (path: string, init?: RequestInit) => {
      if (init?.method === "PUT") throw "network down";
      return new Response(JSON.stringify(path.includes("auth") ? { username: "admin" } : path.includes("keys") ? keys : path.includes("grants") ? grants : producers));
    }));
    renderRoute("/producers");
    await userEvent.click(await screen.findByText("speedtest"));
    await userEvent.click(screen.getByRole("tab", { name: "Retention" }));
    await userEvent.click(screen.getByRole("button", { name: "Save retention" }));
    expect(await screen.findByText("Save failed")).toBeInTheDocument();
  });
});

describe("every column of every list sorts", () => {
  const first = () => screen.getAllByRole("table")[0];

  it("audit, bots, channels, grants and limits", async () => {
    desktop();
    const routes = {
      ...admin, "GET /v1/operator/audit?limit=100": audit, "GET /v1/operator/bots": bots, "GET /v1/operator/destinations": destinations,
      "GET /v1/operator/grants": grants, "GET /v1/operator/producers": producers, "GET /v1/operator/limits": limits,
      "GET /v1/operator/limits/defaults": { rate_per_minute: 1, burst: 1, daily_quota: 1 },
    };
    const cases: [string, string, number][] = [["/audit", "limits updated", 4], ["/bots", "@alpha", 3], ["/channels", "ops", 5], ["/grants", "crawler", 4], ["/limits", "speedtest", 6]];
    for (const [path, text, columns] of cases) {
      mockApi(routes);
      const view = renderRoute(path);
      await screen.findAllByText(text);
      expect(await sortEveryColumn(first())).toBe(columns);
      view.unmount();
    }
  });

  it("producers, their keys and their grants", async () => {
    desktop();
    mockApi({ ...admin, "GET /v1/operator/producers": producers, "GET /v1/operator/producers/p1/keys": keys, "GET /v1/operator/grants": grants });
    renderRoute("/producers");
    await userEvent.click(await screen.findByText("speedtest"));
    await screen.findByText("aaaaaaaa");
    expect(await sortEveryColumn(screen.getAllByRole("table")[0])).toBe(5);
    expect(await sortEveryColumn(screen.getAllByRole("table")[1])).toBe(4);
    await userEvent.click(screen.getByRole("tab", { name: "Grants" }));
    await screen.findByText("ops");
    expect(await sortEveryColumn(screen.getAllByRole("table")[1])).toBe(3);
  });
});

describe("remaining paths", () => {
  it("shows a list page's error with a retry", async () => {
    let fail = true;
    mockApi({ ...admin, "GET /v1/operator/bots": () => (fail ? { status: 500, body: { error: "bots down" } } : bots) });
    renderRoute("/bots");
    expect(await screen.findByText("bots down")).toBeInTheDocument();
    fail = false;
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("@alpha")).toBeInTheDocument();
  });

  it("names unnamed channels by their chat ID when disabling, granting and revoking", async () => {
    desktop();
    const unnamed = { ...destinations[0], id: "d3", name: undefined, chat_id: "-777" };
    const unnamedGrant = { ...grants[0], id: "g9", destination_name: undefined, chat_id: "-777" };
    mockApi({
      ...admin, "GET /v1/operator/destinations": [unnamed], "GET /v1/operator/bots": bots, "POST /v1/operator/destinations/d3/disable": ok,
      "GET /v1/operator/grants": [unnamedGrant], "GET /v1/operator/producers": producers, "POST /v1/operator/grants/g9/revoke": ok,
    });
    const channels = renderRoute("/channels");
    await userEvent.click(await screen.findByRole("button", { name: "Disable" }));
    expect(await screen.findByText("Disable -777?")).toBeInTheDocument();
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Disable channel" }));
    await dialogsClosed();
    channels.unmount();
    renderRoute("/grants");
    await userEvent.click(await screen.findByRole("button", { name: "New grant" }));
    await userEvent.click(within(await screen.findByRole("dialog", { name: "New grant" })).getAllByRole("combobox")[1]);
    expect(await screen.findByRole("option", { name: "-777 (@alpha)" })).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    await userEvent.keyboard("{Escape}");
    await dialogsClosed();
    await userEvent.click(await screen.findByRole("button", { name: "Revoke" }));
    expect(await screen.findByText(/can no longer send to -777/)).toBeInTheDocument();
  });

  it("lets every limit and retention field be edited", async () => {
    desktop();
    mockApi({ ...admin, "GET /v1/operator/limits": limits, "GET /v1/operator/limits/defaults": { rate_per_minute: 1, burst: 1, daily_quota: 1 }, "GET /v1/operator/producers": producers, "GET /v1/operator/producers/p1/keys": [], "GET /v1/operator/grants": [] });
    const view = renderRoute("/limits");
    await userEvent.click(await screen.findByRole("button", { name: "Edit defaults" }));
    await userEvent.clear(screen.getByLabelText(/Burst/));
    await userEvent.type(screen.getByLabelText(/Burst/), "7");
    expect(screen.getByLabelText(/Burst/)).toHaveValue(7);
    view.unmount();
    renderRoute("/producers");
    await userEvent.click(await screen.findByText("speedtest"));
    await userEvent.click(screen.getByRole("tab", { name: "Retention" }));
    await userEvent.clear(screen.getByLabelText(/Keep delivery metadata/));
    await userEvent.type(screen.getByLabelText(/Keep delivery metadata/), "45");
    expect(screen.getByLabelText(/Keep delivery metadata/)).toHaveValue(45);
  });
});
