import type { ReactNode } from "react";
import { Stack } from "./Stack";
import Typography from "@mui/material/Typography";

interface Props { title: string; subtitle?: string; actions?: ReactNode }

export function PageHeader({ title, subtitle, actions }: Props) {
  return (
    <Stack direction="row" justifyContent="space-between" alignItems="flex-start" flexWrap="wrap" gap={2} sx={{ mb: 3 }}>
      <div>
        <Typography variant="h5" component="h1">{title}</Typography>
        {subtitle && <Typography color="text.secondary" sx={{ mt: 0.5, maxWidth: 720 }}>{subtitle}</Typography>}
      </div>
      {actions && <Stack direction="row" gap={1}>{actions}</Stack>}
    </Stack>
  );
}
