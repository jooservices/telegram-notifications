import type { ReactNode } from "react";
import { BrowserRouter, Route, Routes } from "react-router-dom";
import CssBaseline from "@mui/material/CssBaseline";
import { ThemeProvider } from "@mui/material/styles";
import { AuthProvider } from "./auth/AuthContext";
import { AppLayout } from "./components/AppLayout";
import { NotifyProvider } from "./components/Notify";
import { AuditPage } from "./pages/AuditPage";
import { BotsPage } from "./pages/BotsPage";
import { ChannelsPage } from "./pages/ChannelsPage";
import { DashboardPage } from "./pages/DashboardPage";
import { GrantsPage } from "./pages/GrantsPage";
import { LimitsPage } from "./pages/LimitsPage";
import { LoginPage } from "./pages/LoginPage";
import { ProducersPage } from "./pages/ProducersPage";
import { ProfilePage } from "./pages/ProfilePage";
import { theme } from "./theme";

export function Providers({ children }: { children: ReactNode }) {
  return (
    <ThemeProvider theme={theme}>
      <CssBaseline />
      <NotifyProvider>
        <AuthProvider>{children}</AuthProvider>
      </NotifyProvider>
    </ThemeProvider>
  );
}

export function AppRoutes() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route element={<AppLayout />}>
        <Route index element={<DashboardPage />} />
        <Route path="producers" element={<ProducersPage />} />
        <Route path="bots" element={<BotsPage />} />
        <Route path="channels" element={<ChannelsPage />} />
        <Route path="grants" element={<GrantsPage />} />
        <Route path="limits" element={<LimitsPage />} />
        <Route path="audit" element={<AuditPage />} />
        <Route path="profile" element={<ProfilePage />} />
      </Route>
    </Routes>
  );
}

export function App() {
  return (
    <Providers>
      <BrowserRouter>
        <AppRoutes />
      </BrowserRouter>
    </Providers>
  );
}
