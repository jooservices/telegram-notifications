import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";

// One journey through the real console and API; each step builds on the previous one, so the file runs in order.
const csrf = { "X-Requested-With": "jootn-console" };
const state = () => JSON.parse(readFileSync(join(import.meta.dirname, ".state.json"), "utf8")) as { adminPassword: string; environment: Record<string, string> };

async function signIn(page: Page, username: string, password: string) {
  await page.goto("/login");
  await page.getByLabel("Username").fill(username);
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

async function submit(request: APIRequestContext, key: string, destinationId: string, idempotency: string) {
  return request.post("/v1/producer/notifications", {
    headers: { Authorization: `Bearer ${key}`, "Idempotency-Key": idempotency },
    data: { destination_id: destinationId, text: "e2e message" },
  });
}

test.describe.serial("operator console", () => {
  let page: Page;
  let firstKey = "";
  let destinationId = "";
  let password = state().adminPassword;

  test.beforeAll(async ({ browser }) => { page = await browser.newPage(); });
  test.afterAll(async () => { await page.close(); });

  test("protects pages and signs in", async () => {
    await page.goto("/producers");
    await expect(page.getByRole("heading", { name: "Notification Console" })).toBeVisible();
    await signIn(page, "admin", "wrong-password");
    await expect(page.getByText("Username or password is incorrect").or(page.getByText("invalid username or password"))).toBeVisible();
    await signIn(page, "admin", password);
    await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
    await expect(page.getByText("Queue", { exact: true })).toBeVisible();
  });

  test("creates a producer and shows its key once", async () => {
    await page.getByRole("link", { name: "Producers & keys" }).click();
    await page.getByRole("button", { name: "New producer" }).click();
    await page.getByLabel("Name").fill("e2e_producer");
    await page.getByRole("button", { name: "Create and issue key" }).click();
    firstKey = (await page.getByTestId("secret").textContent()) ?? "";
    expect(firstKey.length).toBeGreaterThan(40);
    await page.getByRole("button", { name: "I stored it" }).click();
    await page.reload();
    await expect(page.getByRole("cell", { name: "e2e_producer" })).toBeVisible();
    await expect(page.locator("body")).not.toContainText(firstKey);
  });

  test("registers a bot and a channel without ever showing the token", async () => {
    await page.getByRole("link", { name: "Bots" }).click();
    await page.getByRole("button", { name: "Add bot" }).click();
    await page.getByLabel("Bot token").fill("4242:secret-token-value");
    await page.getByRole("button", { name: "Validate and save" }).click();
    await expect(page.getByText("@bot_4242")).toBeVisible();
    await expect(page.locator("body")).not.toContainText("secret-token-value");
    await page.getByRole("link", { name: "Channels" }).click();
    await page.getByRole("button", { name: "Add channel" }).click();
    const drawer = page.getByRole("dialog", { name: "Add channel" });
    await drawer.getByLabel("Bot").click();
    await page.getByRole("option", { name: "@bot_4242" }).click();
    await drawer.getByLabel("Chat ID or @channel").fill("-1001234500111");
    await drawer.getByLabel("Name (optional)").fill("ops-e2e");
    await drawer.getByRole("button", { name: "Validate and save" }).click();
    await expect(page.getByRole("cell", { name: "ops-e2e" })).toBeVisible();
    const channels = await page.request.get("/v1/operator/destinations", { headers: csrf });
    destinationId = ((await channels.json()) as { id: string }[])[0].id;
  });

  test("grants access and a producer key delivers through the real worker", async ({ request }) => {
    await page.getByRole("link", { name: "Access grants" }).click();
    await page.getByRole("button", { name: "New grant" }).click();
    await page.getByLabel("Producer").click();
    await page.getByRole("option", { name: "e2e_producer" }).click();
    await page.getByLabel("Channel").click();
    await page.getByRole("option", { name: /ops-e2e/ }).click();
    await page.getByRole("button", { name: "Grant access" }).click();
    await expect(page.getByRole("cell", { name: "Active" })).toBeVisible();
    const response = await submit(request, firstKey, destinationId, "e2e-delivery-1");
    expect(response.status()).toBe(202);
    const receipt = (await response.json()) as { id: string };
    execFileSync(join(import.meta.dirname, "..", "..", "bin/telegram-notifications-worker"), { env: { ...process.env, ...state().environment } });
    const read = await request.get(`/v1/producer/notifications/${receipt.id}`, { headers: { Authorization: `Bearer ${firstKey}` } });
    expect(((await read.json()) as { status: string }).status).toBe("delivered");
  });

  test("rate limit is enforced, replay is free and pause stops the producer", async ({ request }) => {
    await page.getByRole("link", { name: "Rate limits" }).click();
    await expect(page.getByRole("cell", { name: "e2e_producer" })).toBeVisible();
    await page.getByRole("row", { name: /e2e_producer/ }).getByRole("button", { name: "Edit" }).click();
    await page.getByLabel("Sustained rate (requests per minute)").fill("6");
    await page.getByLabel("Burst").fill("2");
    await page.getByRole("button", { name: "Save limits" }).click();
    await expect(page.getByRole("row", { name: /e2e_producer/ })).toContainText("custom");
    expect((await submit(request, firstKey, destinationId, "e2e-limit-1")).status()).toBe(202);
    expect((await submit(request, firstKey, destinationId, "e2e-limit-2")).status()).toBe(202);
    const over = await submit(request, firstKey, destinationId, "e2e-limit-3");
    expect(over.status()).toBe(429);
    expect(Number(over.headers()["retry-after"])).toBeGreaterThan(0);
    expect((await submit(request, firstKey, destinationId, "e2e-limit-1")).status()).toBe(202);
    await page.getByRole("row", { name: /e2e_producer/ }).getByRole("button", { name: "Edit" }).click();
    await page.getByRole("button", { name: "Pause producer" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Pause producer" }).click();
    await expect(page.getByRole("row", { name: /e2e_producer/ })).toContainText("paused");
    expect((await submit(request, firstKey, destinationId, "e2e-limit-4")).status()).toBe(429);
  });

  test("rotates keys with overlap and revokes one", async ({ request }) => {
    await page.getByRole("link", { name: "Rate limits" }).click();
    await page.getByRole("row", { name: /e2e_producer/ }).getByRole("button", { name: "Edit" }).click();
    await page.getByLabel("Sustained rate (requests per minute)").fill("600");
    await page.getByLabel("Burst").fill("50");
    await page.getByRole("button", { name: "Save limits" }).click();
    await page.getByRole("link", { name: "Producers & keys" }).click();
    await page.getByRole("row", { name: /e2e_producer/ }).click();
    await page.getByRole("button", { name: "Issue key" }).first().click();
    await page.getByRole("dialog").getByRole("button", { name: "Issue key" }).click();
    const secondKey = (await page.getByTestId("secret").textContent()) ?? "";
    await page.getByRole("button", { name: "I stored it" }).click();
    expect(secondKey).not.toBe(firstKey);
    expect((await submit(request, firstKey, destinationId, "e2e-rotate-1")).status()).toBe(202);
    expect((await submit(request, secondKey, destinationId, "e2e-rotate-2")).status()).toBe(202);
    await page.getByRole("row").filter({ has: page.getByRole("button", { name: "Revoke" }) }).first().getByRole("button", { name: "Revoke" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Revoke key" }).click();
    await expect(page.getByRole("cell", { name: "Revoked" })).toBeVisible();
    const statuses = [(await submit(request, firstKey, destinationId, "e2e-rotate-3")).status(), (await submit(request, secondKey, destinationId, "e2e-rotate-4")).status()].sort();
    expect(statuses).toEqual([202, 401]);
  });

  test("dashboard and audit reflect the work", async () => {
    await page.getByRole("link", { name: "Dashboard" }).click();
    await expect(page.getByText("Deliveries, last 24 hours")).toBeVisible();
    await expect(page.getByText(/Delivered 1/)).toBeVisible();
    await page.getByRole("link", { name: "Audit log" }).click();
    await expect(page.getByRole("cell", { name: "admin" }).first()).toBeVisible();
    await page.getByLabel("Action").click();
    await page.getByRole("option", { name: "issued" }).click();
    await expect(page.getByRole("cell", { name: "issued" }).first()).toBeVisible();
  });

  test("changes the password from the profile page and signs in again", async ({ browser }) => {
    await page.getByRole("link", { name: "admin" }).click();
    await page.getByLabel("Current password").fill(password);
    password = `${password}-changed`;
    await page.getByLabel(/^New password/).fill(password);
    await page.getByLabel("Repeat new password").fill(password);
    await page.getByRole("button", { name: "Change password" }).click();
    await expect(page.getByText("Password changed")).toBeVisible();
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page.getByRole("heading", { name: "Notification Console" })).toBeVisible();
    await signIn(page, "admin", password);
    await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
    const phone = await browser.newPage({ viewport: { width: 390, height: 800 } });
    await signIn(phone, "admin", password);
    await phone.getByRole("button", { name: "Open menu" }).click();
    await phone.getByRole("link", { name: "Bots" }).click();
    await expect(phone.getByRole("heading", { name: "Bots" })).toBeVisible();
    await phone.close();
  });
});
