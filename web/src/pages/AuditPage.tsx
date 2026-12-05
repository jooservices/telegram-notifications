import { useState } from "react";
import MenuItem from "@mui/material/MenuItem";
import TextField from "@mui/material/TextField";
import { api } from "../api/endpoints";
import type { AuditEntry } from "../api/types";
import { useResource } from "../api/useResource";
import type { Column } from "../components/DataTable";
import { ResourcePage } from "../components/ResourcePage";
import { formatTime } from "../components/format";

const actions = ["created", "issued", "revoked", "granted", "disabled", "limits_updated", "retention_updated"];

const columns: Column<AuditEntry>[] = [
  { id: "time", header: "Time", value: (e) => e.id, render: (e) => formatTime(e.occurred_at) },
  { id: "action", header: "Action", value: (e) => e.action, render: (e) => e.action.replaceAll("_", " ") },
  { id: "target", header: "Target", value: (e) => `${e.target_type} ${e.target_id}`, render: (e) => `${e.target_type} ${e.target_id.slice(0, 8)}` },
  { id: "actor", header: "Actor", value: (e) => e.actor },
];

export function AuditPage() {
  const [action, setAction] = useState("");
  const resource = useResource((s) => api.audit(action, s), [action]);
  return (
    <ResourcePage
      title="Audit log"
      subtitle="Operator and delivery events. It never contains keys, tokens or message text."
      resource={resource}
      columns={columns}
      rowKey={(e) => String(e.id)}
      empty={{ title: "No audit entries", hint: "Entries appear when something is created, changed or revoked." }}
      initialSort={{ id: "time", direction: "desc" }}
      above={
        <TextField select size="small" label="Action" value={action} onChange={(e) => setAction(e.target.value)} sx={{ minWidth: 220, mb: 2 }}>
          <MenuItem value="">All actions</MenuItem>
          {actions.map((a) => <MenuItem key={a} value={a}>{a.replaceAll("_", " ")}</MenuItem>)}
        </TextField>
      }
    />
  );
}
