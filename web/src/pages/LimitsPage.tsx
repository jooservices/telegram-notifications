import { useState } from "react";
import Alert from "@mui/material/Alert";
import Box from "@mui/material/Box";
import Button from "@mui/material/Button";
import LinearProgress from "@mui/material/LinearProgress";
import Paper from "@mui/material/Paper";
import { Stack } from "../components/Stack";
import TextField from "@mui/material/TextField";
import Typography from "@mui/material/Typography";
import { api } from "../api/endpoints";
import type { Limits, ProducerLimits } from "../api/types";
import { useResource } from "../api/useResource";
import { ConfirmDialog } from "../components/ConfirmDialog";
import type { Column } from "../components/DataTable";
import { FormDrawer } from "../components/FormDrawer";
import { ErrorState } from "../components/States";
import { useNotify } from "../components/Notify";
import { ResourcePage } from "../components/ResourcePage";
import { formatCount } from "../components/format";

interface Draft { rate: string; burst: string; quota: string }
const toDraft = (l: Limits): Draft => ({ rate: String(l.rate_per_minute), burst: String(l.burst), quota: l.daily_quota === null ? "" : String(l.daily_quota) });

// A blank or malformed field is refused here; Number("") would read as 0 and silently pause the producer.
function parseCount(label: string, raw: string, min: number, max: number): number {
  const text = raw.trim();
  if (!/^\d+$/.test(text)) throw new Error(`${label} must be a whole number.`);
  const value = Number(text);
  if (value < min || value > max) throw new Error(`${label} must be between ${min} and ${max.toLocaleString("en-US")}.`);
  return value;
}
const toLimits = (d: Draft): Limits => ({
  rate_per_minute: parseCount("The rate", d.rate, 0, 100000),
  burst: parseCount("The burst", d.burst, 1, 100000),
  daily_quota: d.quota.trim() === "" ? null : parseCount("The daily quota", d.quota, 1, 100000000),
});

function LimitFields({ draft, onChange }: { draft: Draft; onChange: (d: Draft) => void }) {
  return (
    <>
      <TextField label="Sustained rate (requests per minute)" type="number" value={draft.rate} onChange={(e) => onChange({ ...draft, rate: e.target.value })} helperText="0 pauses the producer." required />
      <TextField label="Burst" type="number" value={draft.burst} onChange={(e) => onChange({ ...draft, burst: e.target.value })} helperText="Requests allowed at once before the rate applies." required />
      <TextField label="Daily quota (empty means none)" type="number" value={draft.quota} onChange={(e) => onChange({ ...draft, quota: e.target.value })} helperText="Counted per UTC day." />
    </>
  );
}

type Edit = { kind: "defaults" } | { kind: "producer"; item: ProducerLimits } | null;

export function LimitsPage() {
  const resource = useResource((s) => api.limits(s), []);
  const defaults = useResource((s) => api.limitDefaults(s), []);
  const notify = useNotify();
  const [edit, setEdit] = useState<Edit>(null);
  const [pausing, setPausing] = useState<ProducerLimits | null>(null);
  const [draft, setDraft] = useState<Draft>({ rate: "", burst: "", quota: "" });
  const open = (next: Edit, limits: Limits) => { setDraft(toDraft(limits)); setEdit(next); };
  const reload = () => { resource.reload(); defaults.reload(); };
  const columns: Column<ProducerLimits>[] = [
    { id: "name", header: "Producer", value: (p) => p.name, render: (p) => <b>{p.name}</b> },
    { id: "rate", header: "Rate / min", value: (p) => p.rate_per_minute, render: (p) => p.rate_per_minute === 0 ? "paused" : formatCount(p.rate_per_minute) },
    { id: "burst", header: "Burst", value: (p) => p.burst },
    { id: "quota", header: "Daily quota", value: (p) => p.daily_quota, render: (p) => p.daily_quota === null ? "none" : formatCount(p.daily_quota) },
    {
      id: "used", header: "Used today", value: (p) => p.used_today,
      render: (p) => (
        <Stack direction="row" gap={1} alignItems="center" sx={{ minWidth: 160 }}>
          {p.daily_quota !== null && <LinearProgress variant="determinate" value={Math.min(100, (p.used_today / p.daily_quota) * 100)} color={p.used_today / p.daily_quota >= 0.9 ? "warning" : "primary"} sx={{ flex: 1 }} />}
          <span>{formatCount(p.used_today)}</span>
        </Stack>
      ),
    },
    { id: "custom", header: "Policy", value: (p) => (p.custom ? "custom" : "default") },
    { id: "actions", header: "", sortable: false, align: "right", render: (p) => <Button size="small" onClick={() => open({ kind: "producer", item: p }, p)}>Edit</Button> },
  ];
  const d = defaults.data;
  return (
    <ResourcePage
      title="Rate limits"
      subtitle="How fast each producer may submit. A replayed idempotency key never uses allowance."
      resource={resource}
      columns={columns}
      rowKey={(p) => p.producer_id}
      empty={{ title: "No producers yet", hint: "Limits apply to producers; create one first." }}
      above={
        <Box sx={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(320px, 1fr))", gap: 2, mb: 2 }}>
          <Paper sx={{ p: 2 }}>
            <Typography variant="overline" color="text.secondary">Defaults for producers without their own policy</Typography>
            {defaults.error && <ErrorState message={defaults.error} onRetry={defaults.reload} />}
            {d && (
              <Stack direction="row" gap={4} sx={{ my: 1 }}>
                <div><Typography variant="h5">{formatCount(d.rate_per_minute)}</Typography><Typography variant="body2" color="text.secondary">requests / minute</Typography></div>
                <div><Typography variant="h5">{formatCount(d.burst)}</Typography><Typography variant="body2" color="text.secondary">burst</Typography></div>
                <div><Typography variant="h5">{d.daily_quota === null ? "none" : formatCount(d.daily_quota)}</Typography><Typography variant="body2" color="text.secondary">daily quota</Typography></div>
              </Stack>
            )}
            <Button size="small" disabled={!d} onClick={() => d && open({ kind: "defaults" }, d)}>Edit defaults</Button>
          </Paper>
          <Alert severity="info">Over the limit, the API answers 429 with a Retry-After value and stores nothing. Invalid or unauthorized requests never use allowance.</Alert>
        </Box>
      }
      below={
        <>
          {edit && (
            <FormDrawer open title={edit.kind === "producer" ? `Edit limits for ${edit.item.name}` : "Edit default limits"}
              description="Saved changes apply to the next request and are written to the audit log." submitLabel="Save limits"
              onSubmit={async () => {
                const limits = toLimits(draft);
                if (edit.kind === "producer") await api.setLimits(edit.item.producer_id, limits); else await api.setLimitDefaults(limits);
                notify("Limits saved"); reload();
              }} onClose={() => setEdit(null)}>
              <LimitFields draft={draft} onChange={setDraft} />
              {edit.kind === "producer" && <Button color="error" onClick={() => { setPausing(edit.item); setEdit(null); }}>Pause producer</Button>}
            </FormDrawer>
          )}
          {pausing && (
            <ConfirmDialog open title={`Pause ${pausing.name}?`} body="The rate is set to 0, so every new submission from this producer gets 429 until you edit the limits again."
              confirmLabel="Pause producer" danger onConfirm={async () => { await api.setLimits(pausing.producer_id, { rate_per_minute: 0, burst: pausing.burst, daily_quota: pausing.daily_quota }); notify("Producer paused"); reload(); }} onClose={() => setPausing(null)} />
          )}
        </>
      }
    />
  );
}
