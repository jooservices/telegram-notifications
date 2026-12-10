import Chip from "@mui/material/Chip";

type Tone = "success" | "warning" | "error" | "default";

// The single place that decides how every status word looks.
const tones: Record<string, [Tone, string]> = {
  active: ["success", "Active"],
  valid: ["success", "Valid"],
  delivered: ["success", "Delivered"],
  disabled: ["default", "Disabled"],
  revoked: ["default", "Revoked"],
  failed: ["error", "Failed"],
  uncertain: ["warning", "Uncertain"],
  needs_validation: ["warning", "Needs validation"],
  paused: ["warning", "Paused"],
};

export function StatusBadge({ status }: { status: string }) {
  const [color, label] = tones[status] ?? ["default", status];
  return <Chip size="small" variant="outlined" color={color} label={label} />;
}
