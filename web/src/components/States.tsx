import type { ReactNode } from "react";
import Alert from "@mui/material/Alert";
import Button from "@mui/material/Button";
import CircularProgress from "@mui/material/CircularProgress";
import { Stack } from "./Stack";
import Typography from "@mui/material/Typography";

export function Loading() {
  return <Stack alignItems="center" sx={{ py: 6 }}><CircularProgress aria-label="Loading" /></Stack>;
}

export function ErrorState({ message, onRetry }: { message: string; onRetry?: () => void }) {
  return (
    <Alert severity="error" action={onRetry && <Button color="inherit" size="small" onClick={onRetry}>Retry</Button>}>
      {message}
    </Alert>
  );
}

export function EmptyState({ title, hint, action }: { title: string; hint?: string; action?: ReactNode }) {
  return (
    <Stack alignItems="center" gap={1} sx={{ py: 6, textAlign: "center" }}>
      <Typography variant="h6">{title}</Typography>
      {hint && <Typography color="text.secondary">{hint}</Typography>}
      {action}
    </Stack>
  );
}
