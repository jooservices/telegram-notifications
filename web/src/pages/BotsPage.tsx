import { useState } from "react";
import Alert from "@mui/material/Alert";
import Button from "@mui/material/Button";
import { Stack } from "../components/Stack";
import TextField from "@mui/material/TextField";
import { api } from "../api/endpoints";
import type { Bot } from "../api/types";
import { useResource } from "../api/useResource";
import { ConfirmDialog } from "../components/ConfirmDialog";
import type { Column } from "../components/DataTable";
import { FormDrawer } from "../components/FormDrawer";
import { useNotify } from "../components/Notify";
import { ResourcePage } from "../components/ResourcePage";
import { StatusBadge } from "../components/StatusBadge";

type Action = { kind: "add" } | { kind: "rotate"; bot: Bot } | { kind: "disable"; bot: Bot } | null;

export function BotsPage() {
  const resource = useResource((s) => api.bots(s), []);
  const notify = useNotify();
  const [action, setAction] = useState<Action>(null);
  const [token, setToken] = useState("");
  const close = () => { setAction(null); setToken(""); };
  const done = (message: string) => { notify(message); resource.reload(); };
  const columns: Column<Bot>[] = [
    { id: "username", header: "Bot", value: (b) => b.username, render: (b) => <b>@{b.username}</b> },
    { id: "telegram", header: "Telegram ID", value: (b) => b.telegram_id },
    { id: "status", header: "Status", value: (b) => b.status, render: (b) => <StatusBadge status={b.status} /> },
    {
      id: "actions", header: "", sortable: false, align: "right",
      render: (b) => (
        <Stack direction="row" gap={1} justifyContent="flex-end">
          <Button size="small" onClick={() => setAction({ kind: "rotate", bot: b })}>Rotate token</Button>
          <Button size="small" color="error" disabled={b.status !== "active"} onClick={() => setAction({ kind: "disable", bot: b })}>Disable</Button>
        </Stack>
      ),
    },
  ];
  return (
    <ResourcePage
      title="Bots"
      subtitle="Telegram bot tokens. Tokens are stored encrypted and are never shown again after saving."
      actions={<Button variant="contained" onClick={() => setAction({ kind: "add" })}>Add bot</Button>}
      resource={resource}
      columns={columns}
      rowKey={(b) => b.id}
      empty={{ title: "No bots yet", hint: "Add a bot token from BotFather to start." }}
      above={<Alert severity="warning" sx={{ mb: 2 }}>Rotating a token disables the bot and its channels first. Validate each channel again afterwards.</Alert>}
      below={
        <>
          <FormDrawer open={action?.kind === "add"} title="Add bot" description="The token is checked with Telegram before it is saved." submitLabel="Validate and save"
            onSubmit={async () => { await api.addBot(token); done("Bot added"); }} onClose={close}>
            <TextField label="Bot token" type="password" autoComplete="off" value={token} onChange={(e) => setToken(e.target.value)} required />
          </FormDrawer>
          {action?.kind === "rotate" && (
            <FormDrawer open title={`Rotate token for @${action.bot.username}`} description="The bot and its channels are disabled until the new token is checked." submitLabel="Rotate token"
              onSubmit={async () => { await api.rotateBot(action.bot.id, token); done("Token rotated. Validate its channels again."); }} onClose={close}>
              <TextField label="New bot token" type="password" autoComplete="off" value={token} onChange={(e) => setToken(e.target.value)} required />
            </FormDrawer>
          )}
          {action?.kind === "disable" && (
            <ConfirmDialog open title={`Disable @${action.bot.username}?`} body="New sends through this bot and all its channels are blocked." confirmLabel="Disable bot" danger
              onConfirm={async () => { await api.disableBot(action.bot.id); done("Bot disabled"); }} onClose={close} />
          )}
        </>
      }
    />
  );
}
