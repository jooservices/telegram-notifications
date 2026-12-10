import { useMemo, useState } from "react";
import Box from "@mui/material/Box";
import Button from "@mui/material/Button";
import MenuItem from "@mui/material/MenuItem";
import { Stack } from "../components/Stack";
import TextField from "@mui/material/TextField";
import { api } from "../api/endpoints";
import type { Destination } from "../api/types";
import { useResource } from "../api/useResource";
import { ConfirmDialog } from "../components/ConfirmDialog";
import type { Column } from "../components/DataTable";
import { FormDrawer } from "../components/FormDrawer";
import { ErrorState } from "../components/States";
import { useNotify } from "../components/Notify";
import { ResourcePage } from "../components/ResourcePage";
import { StatusBadge } from "../components/StatusBadge";

export function ChannelsPage() {
  const resource = useResource((s) => api.destinations(s), []);
  const bots = useResource((s) => api.bots(s), []);
  const notify = useNotify();
  const [adding, setAdding] = useState(false);
  const [disabling, setDisabling] = useState<Destination | null>(null);
  const [botId, setBotId] = useState("");
  const [chatId, setChatId] = useState("");
  const [name, setName] = useState("");
  const [filter, setFilter] = useState("");
  const activeBots = (bots.data ?? []).filter((b) => b.status === "active");
  const rows = useMemo(() => (resource.data ?? []).filter((d) => !filter || d.bot_id === filter), [resource.data, filter]);
  const close = () => { setAdding(false); setBotId(""); setChatId(""); setName(""); };
  const validate = async (d: Destination) => {
    try { await api.validateDestination(d.id); notify("Channel validated"); } catch (e) { notify(e instanceof Error ? e.message : "Validation failed", "error"); }
    resource.reload();
  };
  const columns: Column<Destination>[] = [
    { id: "name", header: "Name", value: (d) => d.name || d.chat_id, render: (d) => <b>{d.name || d.chat_id}</b> },
    { id: "chat", header: "Chat ID", value: (d) => d.chat_id },
    { id: "bot", header: "Bot", value: (d) => d.bot_username, render: (d) => `@${d.bot_username}` },
    { id: "type", header: "Type", value: (d) => d.type },
    { id: "status", header: "Status", value: (d) => d.status, render: (d) => <StatusBadge status={d.status} /> },
    {
      id: "actions", header: "", sortable: false, align: "right",
      render: (d) => (
        <Stack direction="row" gap={1} justifyContent="flex-end">
          <Button size="small" onClick={() => validate(d)}>Validate</Button>
          <Button size="small" color="error" disabled={d.status !== "active"} onClick={() => setDisabling(d)}>Disable</Button>
        </Stack>
      ),
    },
  ];
  return (
    <ResourcePage
      title="Channels"
      subtitle="Telegram chats, groups and channels, each linked to one bot."
      actions={<Button variant="contained" onClick={() => setAdding(true)}>Add channel</Button>}
      resource={{ ...resource, data: resource.data && rows }}
      columns={columns}
      rowKey={(d) => d.id}
      empty={filter ? { title: "No channels for this bot", hint: "Choose another bot or add a channel to this one." } : { title: "No channels yet", hint: "Add a bot first, then link a chat to it." }}
      above={
        <>
        {bots.error && <Box sx={{ mb: 2 }}><ErrorState message={`Bots could not be loaded: ${bots.error}`} onRetry={bots.reload} /></Box>}
        <TextField select size="small" label="Bot" value={filter} onChange={(e) => setFilter(e.target.value)} sx={{ minWidth: 220, mb: 2 }}>
          <MenuItem value="">All bots</MenuItem>
          {(bots.data ?? []).map((b) => <MenuItem key={b.id} value={b.id}>@{b.username}</MenuItem>)}
        </TextField>
        </>
      }
      below={
        <>
          <FormDrawer open={adding} title="Add channel" description="The bot must be a member of the chat and able to post in it." submitLabel="Validate and save"
            onSubmit={async () => { await api.addDestination(botId, chatId, name); notify("Channel added"); resource.reload(); }} onClose={close}>
            <TextField select label="Bot" value={botId} onChange={(e) => setBotId(e.target.value)} required>
              {activeBots.map((b) => <MenuItem key={b.id} value={b.id}>@{b.username}</MenuItem>)}
            </TextField>
            <TextField label="Chat ID or @channel" value={chatId} onChange={(e) => setChatId(e.target.value)} placeholder="-1001234500111" required />
            <TextField label="Name (optional)" value={name} onChange={(e) => setName(e.target.value)} placeholder="ops-alerts" helperText="Only used to recognise the channel here." />
          </FormDrawer>
          {disabling && (
            <ConfirmDialog open title={`Disable ${disabling.name || disabling.chat_id}?`} body="New submissions to this channel are blocked until it is validated again."
              confirmLabel="Disable channel" danger onConfirm={async () => { await api.disableDestination(disabling.id); notify("Channel disabled"); resource.reload(); }} onClose={() => setDisabling(null)} />
          )}
        </>
      }
    />
  );
}
