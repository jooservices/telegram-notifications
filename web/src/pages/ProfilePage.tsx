import { useState, type FormEvent } from "react";
import Alert from "@mui/material/Alert";
import Button from "@mui/material/Button";
import Paper from "@mui/material/Paper";
import { Stack } from "../components/Stack";
import TextField from "@mui/material/TextField";
import Typography from "@mui/material/Typography";
import { api } from "../api/endpoints";
import { messageOf } from "../api/client";
import { useOutletContext } from "react-router-dom";
import type { User } from "../api/types";
import { useNotify } from "../components/Notify";
import { PageHeader } from "../components/PageHeader";

export function ProfilePage() {
  const user = useOutletContext<User>();
  const notify = useNotify();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [again, setAgain] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (next.length < 12) return setError("The new password needs at least 12 characters.");
    if (next !== again) return setError("The new passwords do not match.");
    setBusy(true);
    setError(null);
    try {
      await api.changePassword(current, next);
      setCurrent(""); setNext(""); setAgain("");
      notify("Password changed. Your other sessions were signed out.");
    } catch (e) {
      setError(messageOf(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <PageHeader title="Profile" subtitle="Your own account." />
      <Paper sx={{ p: 3, maxWidth: 480 }}>
        <form onSubmit={submit}>
          <Stack gap={2}>
            <TextField label="Username" value={user.username} disabled />
            <Typography variant="h6">Change password</Typography>
            <TextField label="Current password" type="password" autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} required />
            <TextField label="New password" type="password" autoComplete="new-password" helperText="At least 12 characters." value={next} onChange={(e) => setNext(e.target.value)} required />
            <TextField label="Repeat new password" type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} required />
            {error && <Alert severity="error">{error}</Alert>}
            <Button type="submit" variant="contained" disabled={busy}>Change password</Button>
          </Stack>
        </form>
      </Paper>
    </>
  );
}
