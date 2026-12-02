import Paper from "@mui/material/Paper";
import Typography from "@mui/material/Typography";
import LinearProgress from "@mui/material/LinearProgress";

interface Props { label: string; value: string; caption?: string; progress?: number }

export function StatTile({ label, value, caption, progress }: Props) {
  return (
    <Paper sx={{ p: 2 }}>
      <Typography variant="overline" color="text.secondary">{label}</Typography>
      <Typography variant="h4" sx={{ fontVariantNumeric: "tabular-nums" }}>{value}</Typography>
      {caption && <Typography variant="body2" color="text.secondary">{caption}</Typography>}
      {progress !== undefined && <LinearProgress variant="determinate" value={Math.min(100, progress)} sx={{ mt: 1 }} />}
    </Paper>
  );
}
