// Starts the e2e stack: a Telegram mock, an isolated PostgreSQL schema, the migration and the built API.
import { createServer } from "node:http";
import { spawn, execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { writeFileSync, rmSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const root = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
const base = process.env.JOOTN_TEST_DATABASE_URL;
if (!base) throw new Error("JOOTN_TEST_DATABASE_URL is required");
const schema = `jootn_e2e_${Date.now()}`;
const separator = base.includes("?") ? "&" : "?";
const databaseUrl = `${base}${separator}search_path=${schema}`;
execFileSync("psql", [base, "-v", "ON_ERROR_STOP=1", "-c", `CREATE SCHEMA ${schema}`], { stdio: "ignore" });

// Numeric chat IDs are echoed; a @name gets a stable fake number.
const chatNumber = (raw) => (/^-?\d+$/.test(raw) ? Number(raw) : -(1_000_000_000 + [...raw].reduce((sum, ch) => (sum * 31 + ch.charCodeAt(0)) % 1_000_000, 7)));
let messageId = 0;
const sent = [];
const telegram = createServer((request, response) => {
  let body = "";
  request.on("data", (chunk) => (body += chunk));
  request.on("end", () => {
    const method = request.url.split("/").pop();
    const payload = body.startsWith("{") ? JSON.parse(body) : Object.fromEntries(new URLSearchParams(body));
    const token = decodeURIComponent(request.url.split("/")[1].slice(3));
    const answer = (result) => { response.setHeader("Content-Type", "application/json"); response.end(JSON.stringify({ ok: true, result })); };
    if (method === "getMe") return answer({ id: Number(token.split(":")[0]), is_bot: true, username: `bot_${token.split(":")[0]}` });
    if (method === "getChat") return answer({ id: chatNumber(String(payload.chat_id)), type: "channel" });
    if (method === "getChatMember") return answer({ status: "administrator", can_post_messages: true });
    if (method === "sendMessage") { sent.push(payload.text); return answer({ message_id: ++messageId }); }
    response.statusCode = 404; response.end("{}");
  });
});
await new Promise((resolve) => telegram.listen(18481, "127.0.0.1", resolve));

// Credentials exist only for this run and are handed to the spec through the state file.
const operatorKey = randomBytes(24).toString("hex");
const adminPassword = randomBytes(12).toString("hex");
const environment = {
  ...process.env,
  DATABASE_URL: databaseUrl,
  HTTP_ADDR: "127.0.0.1:18480",
  OPERATOR_API_KEY: operatorKey,
  REGISTRY_ENCRYPTION_KEY: Buffer.alloc(32, 7).toString("base64"),
  TELEGRAM_API_URL: "http://127.0.0.1:18481",
  INITIAL_ADMIN_USERNAME: "admin",
  INITIAL_ADMIN_PASSWORD: adminPassword,
  BOT_MIN_INTERVAL: "100ms",
  DESTINATION_MIN_INTERVAL: "100ms",
};
execFileSync(join(root, "bin/telegram-notifications-migrate"), { env: environment, stdio: "inherit" });
writeFileSync(join(root, "web/e2e/.state.json"), JSON.stringify({ adminPassword, environment: { DATABASE_URL: databaseUrl, OPERATOR_API_KEY: environment.OPERATOR_API_KEY, REGISTRY_ENCRYPTION_KEY: environment.REGISTRY_ENCRYPTION_KEY, TELEGRAM_API_URL: environment.TELEGRAM_API_URL, BOT_MIN_INTERVAL: "100ms", DESTINATION_MIN_INTERVAL: "100ms" } }));
const api = spawn(join(root, "bin/telegram-notifications-api"), { env: environment, stdio: "inherit" });

const cleanup = () => {
  api.kill("SIGTERM");
  telegram.close();
  try { execFileSync("psql", [base, "-c", `DROP SCHEMA ${schema} CASCADE`], { stdio: "ignore" }); } catch { /* the schema is disposable */ }
  rmSync(join(root, "web/e2e/.state.json"), { force: true });
  process.exit(0);
};
process.on("SIGTERM", cleanup);
process.on("SIGINT", cleanup);
api.on("exit", cleanup);
