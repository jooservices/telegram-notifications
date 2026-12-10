import { useState, type FormEvent, type ReactNode } from "react";
import Alert from "@mui/material/Alert";
import Button from "@mui/material/Button";
import Drawer from "@mui/material/Drawer";
import { Stack } from "./Stack";
import Typography from "@mui/material/Typography";
import { messageOf } from "../api/client";

interface Props {
  open: boolean;
  title: string;
  description?: string;
  submitLabel: string;
  onSubmit: () => Promise<void>;
  onClose: () => void;
  children: ReactNode;
}

// A side form: shows the server's error in place and closes only when the request succeeded.
export function FormDrawer({ open, title, description, submitLabel, onSubmit, onClose, children }: Props) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const close = () => { setError(null); onClose(); };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await onSubmit();
      close();
    } catch (e) {
      setError(messageOf(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Drawer anchor="right" open={open} onClose={busy ? undefined : close} slotProps={{ paper: { role: "dialog", "aria-label": title, sx: { width: { xs: "100%", sm: 420 }, p: 3 } } }}>
      <form onSubmit={submit} noValidate>
        <Stack gap={2}>
          <Typography variant="h6">{title}</Typography>
          {description && <Typography color="text.secondary">{description}</Typography>}
          <fieldset disabled={busy} style={{ border: 0, margin: 0, padding: 0, minWidth: 0 }}><Stack gap={2}>{children}</Stack></fieldset>
          {error && <Alert severity="error">{error}</Alert>}
          <Stack direction="row" justifyContent="flex-end" gap={1}>
            <Button onClick={close} disabled={busy}>Cancel</Button>
            <Button type="submit" variant="contained" disabled={busy}>{busy ? "Working…" : submitLabel}</Button>
          </Stack>
        </Stack>
      </form>
    </Drawer>
  );
}
