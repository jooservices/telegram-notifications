import { get, post, put } from "./client";
import type {
  AuditEntry, Bot, Dashboard, Destination, GrantView, IssuedKey, IssuedProducer, Limits, ProducerKey, ProducerLimits,
  ProducerSummary, RetentionPolicy, User,
} from "./types";

const op = "/v1/operator";

export const api = {
  me: (signal?: AbortSignal) => get<User>("/v1/auth/me", signal),
  login: (username: string, password: string) => post<User>("/v1/auth/login", { username, password }),
  logout: () => post<{ status: string }>("/v1/auth/logout"),
  changePassword: (current_password: string, new_password: string) => post<{ status: string }>("/v1/auth/password", { current_password, new_password }),

  dashboard: (s?: AbortSignal) => get<Dashboard>(`${op}/dashboard`, s),

  producers: (s?: AbortSignal) => get<ProducerSummary[]>(`${op}/producers`, s),
  createProducer: (name: string) => post<IssuedProducer>(`${op}/producers`, { name }),
  disableProducer: (id: string) => post<ProducerSummary>(`${op}/producers/${id}/disable`),
  setRetention: (id: string, text_days: number, metadata_days: number) => put<RetentionPolicy>(`${op}/producers/${id}/retention`, { text_days, metadata_days }),
  keys: (id: string, s?: AbortSignal) => get<ProducerKey[]>(`${op}/producers/${id}/keys`, s),
  issueKey: (id: string) => post<IssuedKey>(`${op}/producers/${id}/keys`),
  revokeKey: (id: string, keyId: string) => post<ProducerKey>(`${op}/producers/${id}/keys/${keyId}/revoke`),

  bots: (s?: AbortSignal) => get<Bot[]>(`${op}/bots`, s),
  addBot: (token: string) => post<Bot>(`${op}/bots`, { token }),
  rotateBot: (id: string, token: string) => post<Bot>(`${op}/bots/${id}/rotate`, { token }),
  disableBot: (id: string) => post<Bot>(`${op}/bots/${id}/disable`),

  destinations: (s?: AbortSignal) => get<Destination[]>(`${op}/destinations`, s),
  addDestination: (bot_id: string, chat_id: string, name: string) => post<Destination>(`${op}/destinations`, { bot_id, chat_id, name }),
  validateDestination: (id: string) => post<Destination>(`${op}/destinations/${id}/validate`),
  disableDestination: (id: string) => post<Destination>(`${op}/destinations/${id}/disable`),

  grants: (s?: AbortSignal) => get<GrantView[]>(`${op}/grants`, s),
  grant: (producer_id: string, destination_id: string) => post<GrantView>(`${op}/grants`, { producer_id, destination_id }),
  revokeGrant: (id: string) => post<GrantView>(`${op}/grants/${id}/revoke`),

  limits: (s?: AbortSignal) => get<ProducerLimits[]>(`${op}/limits`, s),
  limitDefaults: (s?: AbortSignal) => get<Limits>(`${op}/limits/defaults`, s),
  setLimitDefaults: (limits: Limits) => put<Limits>(`${op}/limits/defaults`, limits),
  setLimits: (id: string, limits: Limits) => put<ProducerLimits>(`${op}/producers/${id}/limits`, limits),

  audit: (action: string, s?: AbortSignal) => get<AuditEntry[]>(`${op}/audit?limit=100${action ? `&action=${encodeURIComponent(action)}` : ""}`, s),
};
