import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from "react";
import Alert from "@mui/material/Alert";
import Snackbar from "@mui/material/Snackbar";

type Severity = "success" | "error";
type Notify = (message: string, severity?: Severity) => void;
const Context = createContext<Notify | null>(null);

export function useNotify(): Notify {
  const value = useContext(Context);
  if (!value) throw new Error("useNotify needs NotifyProvider");
  return value;
}

export function NotifyProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const [note, setNote] = useState<{ message: string; severity: Severity }>({ message: "", severity: "success" });
  const notify = useCallback<Notify>((message, severity = "success") => { setNote({ message, severity }); setOpen(true); }, []);
  const value = useMemo(() => notify, [notify]);
  return (
    <Context.Provider value={value}>
      {children}
      <Snackbar open={open} autoHideDuration={4000} onClose={(_, reason) => { if (reason !== "clickaway") setOpen(false); }} anchorOrigin={{ vertical: "bottom", horizontal: "right" }}>
        <Alert severity={note.severity} variant="filled" onClose={() => setOpen(false)}>{note.message}</Alert>
      </Snackbar>
    </Context.Provider>
  );
}
