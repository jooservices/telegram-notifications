export const t = "2026-12-02T03:00:00Z";
export const producers = [
  { id: "p1", name: "speedtest", status: "active", created_at: t, active_keys: 2, last_key_use: t, text_days: 30, metadata_days: 90 },
  { id: "p2", name: "crawler", status: "disabled", created_at: t, active_keys: 0, text_days: 7, metadata_days: 30 },
];
export const keys = [
  { id: "aaaaaaaa-1111", producer_id: "p1", status: "active", created_at: t, last_used_at: t },
  { id: "bbbbbbbb-2222", producer_id: "p1", status: "revoked", created_at: t, revoked_at: t },
];
export const bots = [
  { id: "b1", telegram_id: 111, username: "alpha", status: "active", version: 1 },
  { id: "b2", telegram_id: 222, username: "beta", status: "disabled", version: 2 },
];
export const destinations = [
  { id: "d1", bot_id: "b1", chat_id: "-100", type: "channel", status: "active", version: 1, name: "ops", bot_username: "alpha" },
  { id: "d2", bot_id: "b2", chat_id: "@room", type: "supergroup", status: "disabled", version: 1, bot_username: "beta" },
];
export const grants = [
  { id: "g1", producer_id: "p1", destination_id: "d1", status: "active", producer_name: "speedtest", chat_id: "-100", destination_name: "ops", bot_username: "alpha" },
  { id: "g2", producer_id: "p1", destination_id: "d2", status: "revoked", producer_name: "speedtest", chat_id: "@room", bot_username: "beta" },
  { id: "g3", producer_id: "p2", destination_id: "d1", status: "active", producer_name: "crawler", chat_id: "-100", destination_name: "ops", bot_username: "alpha" },
];
export const limits = [
  { producer_id: "p1", name: "speedtest", rate_per_minute: 60, burst: 20, daily_quota: 10000, custom: false, used_today: 100 },
  { producer_id: "p2", name: "crawler", rate_per_minute: 0, burst: 1, daily_quota: null, custom: true, used_today: 5 },
  { producer_id: "p3", name: "hot", rate_per_minute: 6, burst: 2, daily_quota: 10, custom: true, used_today: 9 },
];
export const audit = [
  { id: 3, actor: "user:admin", target_type: "producer_key", target_id: "aaaaaaaa-1111-2222", action: "issued", occurred_at: t },
  { id: 2, actor: "operator:x", target_type: "grant", target_id: "bbbbbbbb-1111-2222", action: "limits_updated", occurred_at: t },
];
