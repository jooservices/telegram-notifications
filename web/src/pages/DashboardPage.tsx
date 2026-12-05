import { Link as RouterLink } from "react-router-dom";
import Alert from "@mui/material/Alert";
import Box from "@mui/material/Box";
import Chip from "@mui/material/Chip";
import Link from "@mui/material/Link";
import Paper from "@mui/material/Paper";
import { Stack } from "../components/Stack";
import Typography from "@mui/material/Typography";
import { api } from "../api/endpoints";
import type { Attention, Hour } from "../api/types";
import { useResource } from "../api/useResource";
import { PageHeader } from "../components/PageHeader";
import { StatTile } from "../components/StatTile";
import { ErrorState, Loading } from "../components/States";
import { formatCount, formatTime } from "../components/format";

const attentionLink: Record<string, string> = { destination_disabled: "/channels", quota_high: "/limits", uncertain: "/audit" };

function Bars({ hours }: { hours: Hour[] }) {
  const peak = Math.max(1, ...hours.map((h) => h.delivered + h.failed + h.uncertain));
  return (
    <Box role="img" aria-label="Deliveries per hour, last 24 hours" sx={{ display: "flex", alignItems: "flex-end", gap: "3px", height: 72 }}>
      {hours.map((h) => {
        const total = h.delivered + h.failed + h.uncertain;
        return <Box key={h.hour} title={`${total} deliveries`} sx={{ flex: 1, minHeight: 2, height: `${Math.max(3, (total / peak) * 100)}%`, borderRadius: "2px 2px 0 0", bgcolor: h.failed + h.uncertain > 0 ? "error.main" : "primary.main" }} />;
      })}
    </Box>
  );
}

function AttentionItem({ item }: { item: Attention }) {
  return (
    <Alert severity="warning" action={<Link component={RouterLink} to={attentionLink[item.kind] ?? "/"}>Open</Link>}>
      <b>{item.subject}</b> {item.detail}
    </Alert>
  );
}

export function DashboardPage() {
  const dashboard = useResource((s) => api.dashboard(s), []);
  const recent = useResource((s) => api.audit("", s), []);
  const d = dashboard.data;
  return (
    <>
      <PageHeader title="Dashboard" subtitle="State of the notification service right now." />
      {dashboard.error && <ErrorState message={dashboard.error} onRetry={dashboard.reload} />}
      {!d && !dashboard.error && <Loading />}
      {d && (
        <Stack gap={3}>
          <Box sx={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(200px, 1fr))", gap: 2 }}>
            <StatTile label="Producers" value={formatCount(d.producers.total)} caption={`${d.producers.active} active, ${d.producers.disabled} disabled`} />
            <StatTile label="Bots" value={formatCount(d.bots.total)} caption={`${d.bots.active} active, ${d.bots.disabled} disabled`} />
            <StatTile label="Channels" value={formatCount(d.destinations.total)} caption={`${d.destinations.active} active, ${d.destinations.disabled} disabled`} />
            <StatTile label="Queue" value={formatCount(d.queue.pending)} caption={`of ${formatCount(d.queue.max)} pending allowed`} progress={(d.queue.pending / d.queue.max) * 100} />
          </Box>
          <Box sx={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(320px, 1fr))", gap: 2 }}>
            <Paper sx={{ p: 2 }}>
              <Typography variant="h6" sx={{ mb: 2 }}>Deliveries, last 24 hours</Typography>
              <Bars hours={d.deliveries} />
              <Stack direction="row" gap={1} sx={{ mt: 2 }} flexWrap="wrap">
                <Chip color="success" variant="outlined" label={`Delivered ${formatCount(d.totals.delivered)}`} />
                <Chip color="error" variant="outlined" label={`Failed ${formatCount(d.totals.failed)}`} />
                <Chip color="warning" variant="outlined" label={`Uncertain ${formatCount(d.totals.uncertain)}`} />
              </Stack>
            </Paper>
            <Paper sx={{ p: 2 }}>
              <Typography variant="h6" sx={{ mb: 2 }}>Needs attention</Typography>
              <Stack gap={1}>
                {d.attention.length === 0 && <Typography color="text.secondary">Nothing needs attention.</Typography>}
                {d.attention.map((item) => <AttentionItem key={`${item.kind}-${item.subject}`} item={item} />)}
              </Stack>
            </Paper>
          </Box>
          <Paper sx={{ p: 2 }}>
            <Stack direction="row" justifyContent="space-between" sx={{ mb: 1 }}>
              <Typography variant="h6">Recent audit</Typography>
              <Link component={RouterLink} to="/audit">View all</Link>
            </Stack>
            {recent.error && <ErrorState message={recent.error} onRetry={recent.reload} />}
            {recent.data?.slice(0, 5).map((e) => (
              <Stack key={e.id} direction="row" gap={2} sx={{ py: 0.5 }}>
                <Typography color="text.secondary" sx={{ minWidth: 130 }}>{formatTime(e.occurred_at)}</Typography>
                <Typography sx={{ flex: 1 }}>{e.action.replaceAll("_", " ")} · {e.target_type}</Typography>
                <Typography color="text.secondary">{e.actor}</Typography>
              </Stack>
            ))}
            {recent.data?.length === 0 && <Typography color="text.secondary">No audit entries yet.</Typography>}
          </Paper>
        </Stack>
      )}
    </>
  );
}
