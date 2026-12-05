import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { api } from "../api/endpoints";
import { sessionExpired } from "../api/client";
import type { User } from "../api/types";
import { Loading } from "../components/States";

interface Auth {
  user: User | null;
  login: (username: string, password: string) => Promise<void>;
  logout: () => Promise<void>;
}

const Context = createContext<Auth | null>(null);

export function useAuth(): Auth {
  const value = useContext(Context);
  if (!value) throw new Error("useAuth needs AuthProvider");
  return value;
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null);
  const [checked, setChecked] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    api.me(controller.signal).then(setUser).catch(() => setUser(null)).finally(() => { if (!controller.signal.aborted) setChecked(true); });
    const expired = () => setUser(null);
    window.addEventListener(sessionExpired, expired);
    return () => { controller.abort(); window.removeEventListener(sessionExpired, expired); };
  }, []);
  const login = useCallback(async (username: string, password: string) => setUser(await api.login(username, password)), []);
  // An expired session makes the call fail; the person still leaves, so the screen never stays signed in.
  const logout = useCallback(async () => { await api.logout().catch(() => undefined); setUser(null); }, []);
  const value = useMemo(() => ({ user, login, logout }), [user, login, logout]);
  if (!checked) return <Loading />;
  return <Context.Provider value={value}>{children}</Context.Provider>;
}
