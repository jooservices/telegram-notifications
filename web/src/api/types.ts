// Shapes of the operator API. They carry no secret except IssuedKey.api_key, which exists only in its creation response.
export interface User { username: string }
export interface Counts { total: number; active: number; disabled: number }
export interface Hour { hour: string; delivered: number; failed: number; uncertain: number }
export interface Attention { kind: string; subject: string; detail?: string }
export interface Dashboard {
  producers: Counts; bots: Counts; destinations: Counts;
  queue: { pending: number; max: number };
  deliveries: Hour[];
  totals: { delivered: number; failed: number; uncertain: number };
  attention: Attention[];
}
export interface ProducerSummary { id: string; name: string; status: string; created_at: string; active_keys: number; last_key_use?: string; text_days: number; metadata_days: number }
export interface ProducerKey { id: string; producer_id: string; status: string; created_at: string; last_used_at?: string; revoked_at?: string }
export interface IssuedKey extends ProducerKey { api_key: string }
export interface IssuedProducer { id: string; name: string; status: string; api_key: string }
export interface RetentionPolicy { producer_id: string; text_days: number; metadata_days: number }
export interface Bot { id: string; telegram_id: number; username: string; status: string; version: number }
export interface Destination { id: string; bot_id: string; chat_id: string; type: string; status: string; version: number; name?: string; bot_username?: string }
export interface GrantView { id: string; producer_id: string; destination_id: string; status: string; producer_name: string; chat_id: string; destination_name?: string; bot_username: string }
export interface Limits { rate_per_minute: number; burst: number; daily_quota: number | null }
export interface ProducerLimits extends Limits { producer_id: string; name: string; custom: boolean; used_today: number }
export interface AuditEntry { id: number; actor: string; target_type: string; target_id: string; action: string; occurred_at: string }
