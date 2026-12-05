import Alert from "@mui/material/Alert";
import Box from "@mui/material/Box";
import Button from "@mui/material/Button";
import Dialog from "@mui/material/Dialog";
import DialogActions from "@mui/material/DialogActions";
import DialogContent from "@mui/material/DialogContent";
import DialogTitle from "@mui/material/DialogTitle";
import { useNotify } from "./Notify";

interface Props { title: string; secret: string | null; onClose: () => void }

// Shows a secret exactly once. The caller drops the value when this closes, so it cannot be shown again.
export function SecretOnceDialog({ title, secret, onClose }: Props) {
  const notify = useNotify();
  const value = secret ?? "";
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      notify("Copied");
    } catch {
      notify("Copy failed. Select the key and copy it by hand.", "error");
    }
  };
  return (
    <Dialog open={secret !== null} fullWidth maxWidth="sm">
      <DialogTitle>{title}</DialogTitle>
      <DialogContent>
        <Alert severity="warning" sx={{ mb: 2 }}>Copy it now. It is shown only once and cannot be retrieved later.</Alert>
        <Box data-testid="secret" sx={{ fontFamily: "monospace", p: 1.5, border: 1, borderColor: "primary.main", borderRadius: 1, wordBreak: "break-all", userSelect: "all" }}>
          {value}
        </Box>
      </DialogContent>
      <DialogActions>
        <Button onClick={copy}>Copy key</Button>
        <Button variant="contained" onClick={onClose}>I stored it</Button>
      </DialogActions>
    </Dialog>
  );
}
