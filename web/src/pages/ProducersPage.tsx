import { useMemo, useState } from "react";
import Button from "@mui/material/Button";
import Paper from "@mui/material/Paper";
import { Stack } from "../components/Stack";
import Tab from "@mui/material/Tab";
import Tabs from "@mui/material/Tabs";
import TextField from "@mui/material/TextField";
import Typography from "@mui/material/Typography";
import { api } from "../api/endpoints";
import { messageOf } from "../api/client";
import type { ProducerKey, ProducerSummary } from "../api/types";
import { useResource } from "../api/useResource";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { DataTable, type Column } from "../components/DataTable";
import { FormDrawer } from "../components/FormDrawer";
import { useNotify } from "../components/Notify";
import { ResourcePage } from "../components/ResourcePage";
import { SecretOnceDialog } from "../components/SecretOnceDialog";
import { StatusBadge } from "../components/StatusBadge";
import { ErrorState, Loading } from "../components/States";
import { formatTime } from "../components/format";

const columns: Column<ProducerSummary>[] = [
  { id: "name", header: "Name", value: (p) => p.name, render: (p) => <b>{p.name}</b> },
  { id: "status", header: "Status", value: (p) => p.status, render: (p) => <StatusBadge status={p.status} /> },
  { id: "keys", header: "Active keys", value: (p) => p.active_keys },
  { id: "used", header: "Last key use", value: (p) => p.last_key_use ?? null, render: (p) => formatTime(p.last_key_use) },
  { id: "created", header: "Created", value: (p) => p.created_at, render: (p) => formatTime(p.created_at) },
];

function KeysTab({ producer, onIssue, onChanged, reloadToken }: { producer: ProducerSummary; onIssue: () => void; onChanged: () => void; reloadToken: number }) {
  const keys = useResource((s) => api.keys(producer.id, s), [producer.id, reloadToken]);
  const notify = useNotify();
  const [revoking, setRevoking] = useState<ProducerKey | null>(null);
  const keyColumns: Column<ProducerKey>[] = [
    { id: "id", header: "Key ID", value: (k) => k.id, render: (k) => <code>{k.id.slice(0, 8)}</code> },
    { id: "status", header: "Status", value: (k) => k.status, render: (k) => <StatusBadge status={k.status} /> },
    { id: "created", header: "Created", value: (k) => k.created_at, render: (k) => formatTime(k.created_at) },
    { id: "used", header: "Last used", value: (k) => k.last_used_at ?? null, render: (k) => formatTime(k.last_used_at) },
    { id: "actions", header: "", sortable: false, align: "right", render: (k) => k.status === "active" ? <Button size="small" color="error" onClick={() => setRevoking(k)}>Revoke</Button> : null },
  ];
  if (keys.error) return <ErrorState message={keys.error} onRetry={keys.reload} />;
  if (!keys.data) return <Loading />;
  return (
    <Stack gap={1}>
      <DataTable columns={keyColumns} rows={keys.data} rowKey={(k) => k.id} empty={{ title: "No keys", hint: "Issue a key so this producer can submit." }} initialSort={{ id: "created", direction: "desc" }} />
      <Typography variant="body2" color="text.secondary">
        Raw keys and hashes are never shown. A revoked key is rejected on its next request; the other keys keep working.{" "}
        <Button size="small" onClick={onIssue} disabled={producer.status !== "active"}>Issue key</Button>
      </Typography>
      {revoking && (
        <ConfirmDialog open title={`Revoke key ${revoking.id.slice(0, 8)}?`} body="It is rejected on its next request. The other keys of this producer keep working." confirmLabel="Revoke key" danger
          onConfirm={async () => { await api.revokeKey(producer.id, revoking.id); notify("Key revoked"); keys.reload(); onChanged(); }} onClose={() => setRevoking(null)} />
      )}
    </Stack>
  );
}

function GrantsTab({ producer }: { producer: ProducerSummary }) {
  const grants = useResource((s) => api.grants(s), []);
  const notify = useNotify();
  if (grants.error) return <ErrorState message={grants.error} onRetry={grants.reload} />;
  if (!grants.data) return <Loading />;
  const mine = grants.data.filter((g) => g.producer_id === producer.id);
  const grantColumns: Column<(typeof mine)[number]>[] = [
    { id: "channel", header: "Channel", value: (g) => g.destination_name || g.chat_id },
    { id: "bot", header: "Bot", value: (g) => g.bot_username, render: (g) => `@${g.bot_username}` },
    { id: "status", header: "Status", value: (g) => g.status, render: (g) => <StatusBadge status={g.status} /> },
    { id: "actions", header: "", sortable: false, align: "right", render: (g) => g.status === "active" ? <Button size="small" color="error" onClick={async () => { try { await api.revokeGrant(g.id); notify("Grant revoked"); grants.reload(); } catch (e) { notify(messageOf(e), "error"); } }}>Revoke</Button> : null },
  ];
  return <DataTable columns={grantColumns} rows={mine} rowKey={(g) => g.id} empty={{ title: "No grants", hint: "Create one on the Access grants page." }} />;
}

function RetentionTab({ producer, onSaved }: { producer: ProducerSummary; onSaved: () => void }) {
  const notify = useNotify();
  const [text, setText] = useState(String(producer.text_days));
  const [metadata, setMetadata] = useState(String(producer.metadata_days));
  const [error, setError] = useState<string | null>(null);
  const save = async () => {
    setError(null);
    try { await api.setRetention(producer.id, Number(text), Number(metadata)); notify("Retention saved"); onSaved(); } catch (e) { setError(e instanceof Error ? e.message : "Save failed"); }
  };
  return (
    <Stack gap={2} sx={{ maxWidth: 420 }}>
      <TextField label="Keep message text (days, 1 to 30)" type="number" value={text} onChange={(e) => setText(e.target.value)} />
      <TextField label="Keep delivery metadata (days, up to 90)" type="number" value={metadata} onChange={(e) => setMetadata(e.target.value)} error={error !== null} helperText={error ?? "Not shorter than the text period."} />
      <div><Button variant="contained" onClick={save}>Save retention</Button></div>
    </Stack>
  );
}

export function ProducersPage() {
  const resource = useResource((s) => api.producers(s), []);
  const notify = useNotify();
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [tab, setTab] = useState("keys");
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [secret, setSecret] = useState<string | null>(null);
  const [secretTitle, setSecretTitle] = useState("");
  const [issuing, setIssuing] = useState(false);
  const [disabling, setDisabling] = useState(false);
  const [keysVersion, setKeysVersion] = useState(0);
  const selected = useMemo(() => resource.data?.find((p) => p.id === selectedId) ?? null, [resource.data, selectedId]);
  const refresh = () => { resource.reload(); setKeysVersion((n) => n + 1); };
  const showSecret = (title: string, value: string) => { setSecretTitle(title); setSecret(value); };
  return (
    <ResourcePage
      title="Producers & keys"
      subtitle="Applications that send notifications. A producer can hold several keys, so you can rotate without downtime."
      actions={<Button variant="contained" onClick={() => setCreating(true)}>New producer</Button>}
      resource={resource}
      columns={columns}
      rowKey={(p) => p.id}
      empty={{ title: "No producers yet", hint: "Create a producer to get its first API key." }}
      selectedKey={selectedId ?? undefined}
      onSelect={(p) => setSelectedId(p.id)}
      below={
        <>
          {selected && (
            <Paper sx={{ p: 2, mt: 3 }}>
              <Stack direction="row" justifyContent="space-between" alignItems="center" flexWrap="wrap" gap={1} sx={{ mb: 1 }}>
                <Typography variant="h6">{selected.name}</Typography>
                <Stack direction="row" gap={1}>
                  <Button variant="contained" disabled={selected.status !== "active"} onClick={() => setIssuing(true)}>Issue key</Button>
                  <Button color="error" disabled={selected.status !== "active"} onClick={() => setDisabling(true)}>Disable producer</Button>
                </Stack>
              </Stack>
              <Tabs value={tab} onChange={(_, v: string) => setTab(v)} sx={{ mb: 2 }}>
                <Tab value="keys" label="Keys" />
                <Tab value="grants" label="Grants" />
                <Tab value="retention" label="Retention" />
              </Tabs>
              {tab === "keys" && <KeysTab key={selected.id} producer={selected} reloadToken={keysVersion} onIssue={() => setIssuing(true)} onChanged={resource.reload} />}
              {tab === "grants" && <GrantsTab producer={selected} />}
              {tab === "retention" && <RetentionTab key={selected.id} producer={selected} onSaved={resource.reload} />}
            </Paper>
          )}
          <FormDrawer open={creating} title="New producer" description="The first key is shown once, right after creation." submitLabel="Create and issue key"
            onSubmit={async () => { const created = await api.createProducer(name); showSecret(`API key for ${created.name}`, created.api_key); setSelectedId(created.id); refresh(); }}
            onClose={() => { setCreating(false); setName(""); }}>
            <TextField label="Name" value={name} onChange={(e) => setName(e.target.value)} placeholder="speedtest" helperText="Lowercase, 3 to 64 characters, starting with a letter. Digits, _ and - allowed." required />
          </FormDrawer>
          {selected && issuing && (
            <ConfirmDialog open title={`Issue a key for ${selected.name}?`} body="The new key works next to the existing ones. Install it in the producer, check it, then revoke the old key." confirmLabel="Issue key"
              onConfirm={async () => { const key = await api.issueKey(selected.id); showSecret(`New API key for ${selected.name}`, key.api_key); refresh(); }} onClose={() => setIssuing(false)} />
          )}
          {selected && disabling && (
            <ConfirmDialog open title={`Disable ${selected.name}?`} body="All keys of this producer stop working for new submissions immediately. Use this as the emergency stop." confirmLabel="Disable producer" danger
              onConfirm={async () => { await api.disableProducer(selected.id); notify("Producer disabled"); refresh(); }} onClose={() => setDisabling(false)} />
          )}
          <SecretOnceDialog title={secretTitle} secret={secret} onClose={() => setSecret(null)} />
        </>
      }
    />
  );
}
