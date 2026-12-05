import { useState } from "react";
import Box from "@mui/material/Box";
import Button from "@mui/material/Button";
import MenuItem from "@mui/material/MenuItem";
import TextField from "@mui/material/TextField";
import { api } from "../api/endpoints";
import type { GrantView } from "../api/types";
import { useResource } from "../api/useResource";
import { ConfirmDialog } from "../components/ConfirmDialog";
import type { Column } from "../components/DataTable";
import { FormDrawer } from "../components/FormDrawer";
import { ErrorState } from "../components/States";
import { useNotify } from "../components/Notify";
import { ResourcePage } from "../components/ResourcePage";
import { StatusBadge } from "../components/StatusBadge";

export function GrantsPage() {
  const resource = useResource((s) => api.grants(s), []);
  const producers = useResource((s) => api.producers(s), []);
  const channels = useResource((s) => api.destinations(s), []);
  const notify = useNotify();
  const [adding, setAdding] = useState(false);
  const [revoking, setRevoking] = useState<GrantView | null>(null);
  const [producerId, setProducerId] = useState("");
  const [destinationId, setDestinationId] = useState("");
  const close = () => { setAdding(false); setProducerId(""); setDestinationId(""); };
  const grantAgain = async (g: GrantView) => {
    try { await api.grant(g.producer_id, g.destination_id); notify("Access granted"); } catch (e) { notify(e instanceof Error ? e.message : "Grant failed", "error"); }
    resource.reload();
  };
  const columns: Column<GrantView>[] = [
    { id: "producer", header: "Producer", value: (g) => g.producer_name, render: (g) => <b>{g.producer_name}</b> },
    { id: "channel", header: "Channel", value: (g) => g.destination_name || g.chat_id, render: (g) => g.destination_name || g.chat_id },
    { id: "bot", header: "Bot", value: (g) => g.bot_username, render: (g) => `@${g.bot_username}` },
    { id: "status", header: "Status", value: (g) => g.status, render: (g) => <StatusBadge status={g.status} /> },
    {
      id: "actions", header: "", sortable: false, align: "right",
      render: (g) => g.status === "active"
        ? <Button size="small" color="error" onClick={() => setRevoking(g)}>Revoke</Button>
        : <Button size="small" onClick={() => grantAgain(g)}>Grant again</Button>,
    },
  ];
  return (
    <ResourcePage
      title="Access grants"
      subtitle="Which producer may send to which channel. Revoking stops new submissions at once; messages already queued still go out."
      actions={<Button variant="contained" onClick={() => setAdding(true)}>New grant</Button>}
      resource={resource}
      columns={columns}
      rowKey={(g) => g.id}
      empty={{ title: "No grants yet", hint: "A producer cannot send anything until it is granted a channel." }}
      above={
        <>
          {producers.error && <Box sx={{ mb: 2 }}><ErrorState message={`Producers could not be loaded: ${producers.error}`} onRetry={producers.reload} /></Box>}
          {channels.error && <Box sx={{ mb: 2 }}><ErrorState message={`Channels could not be loaded: ${channels.error}`} onRetry={channels.reload} /></Box>}
        </>
      }
      below={
        <>
          <FormDrawer open={adding} title="New grant" submitLabel="Grant access"
            onSubmit={async () => { await api.grant(producerId, destinationId); notify("Access granted"); resource.reload(); }} onClose={close}>
            <TextField select label="Producer" value={producerId} onChange={(e) => setProducerId(e.target.value)} required>
              {(producers.data ?? []).filter((p) => p.status === "active").map((p) => <MenuItem key={p.id} value={p.id}>{p.name}</MenuItem>)}
            </TextField>
            <TextField select label="Channel" value={destinationId} onChange={(e) => setDestinationId(e.target.value)} required>
              {(channels.data ?? []).filter((c) => c.status === "active").map((c) => <MenuItem key={c.id} value={c.id}>{c.name || c.chat_id} (@{c.bot_username})</MenuItem>)}
            </TextField>
          </FormDrawer>
          {revoking && (
            <ConfirmDialog open title="Revoke this grant?" body={`${revoking.producer_name} can no longer send to ${revoking.destination_name || revoking.chat_id}.`}
              confirmLabel="Revoke access" danger onConfirm={async () => { await api.revokeGrant(revoking.id); notify("Grant revoked"); resource.reload(); }} onClose={() => setRevoking(null)} />
          )}
        </>
      }
    />
  );
}
