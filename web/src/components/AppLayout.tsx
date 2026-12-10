import { useState, type ReactElement } from "react";
import { NavLink, Navigate, Outlet, useNavigate } from "react-router-dom";
import AppBar from "@mui/material/AppBar";
import Box from "@mui/material/Box";
import Divider from "@mui/material/Divider";
import Drawer from "@mui/material/Drawer";
import IconButton from "@mui/material/IconButton";
import List from "@mui/material/List";
import ListItemButton from "@mui/material/ListItemButton";
import ListItemIcon from "@mui/material/ListItemIcon";
import ListItemText from "@mui/material/ListItemText";
import Toolbar from "@mui/material/Toolbar";
import Typography from "@mui/material/Typography";
import useMediaQuery from "@mui/material/useMediaQuery";
import { useTheme } from "@mui/material/styles";
import DashboardIcon from "@mui/icons-material/Dashboard";
import VpnKeyIcon from "@mui/icons-material/VpnKey";
import SmartToyIcon from "@mui/icons-material/SmartToy";
import ChatIcon from "@mui/icons-material/Chat";
import VerifiedUserIcon from "@mui/icons-material/VerifiedUser";
import SpeedIcon from "@mui/icons-material/Speed";
import ListAltIcon from "@mui/icons-material/ListAlt";
import PersonIcon from "@mui/icons-material/Person";
import LogoutIcon from "@mui/icons-material/Logout";
import MenuIcon from "@mui/icons-material/Menu";
import { messageOf } from "../api/client";
import { useAuth } from "../auth/AuthContext";
import { useNotify } from "./Notify";

const width = 232;

interface Item { to: string; label: string; icon: ReactElement }
export const navItems: Item[] = [
  { to: "/", label: "Dashboard", icon: <DashboardIcon /> },
  { to: "/producers", label: "Producers & keys", icon: <VpnKeyIcon /> },
  { to: "/bots", label: "Bots", icon: <SmartToyIcon /> },
  { to: "/channels", label: "Channels", icon: <ChatIcon /> },
  { to: "/grants", label: "Access grants", icon: <VerifiedUserIcon /> },
  { to: "/limits", label: "Rate limits", icon: <SpeedIcon /> },
  { to: "/audit", label: "Audit log", icon: <ListAltIcon /> },
];

// The signed-in shell: side navigation plus the page content. Anonymous visitors go to the login page.
export function AppLayout() {
  const { user, logout } = useAuth();
  const notify = useNotify();
  const navigate = useNavigate();
  const theme = useTheme();
  const wide = useMediaQuery(theme.breakpoints.up("md"));
  const [open, setOpen] = useState(false);
  if (!user) return <Navigate to="/login" replace />;
  const link = (item: Item) => (
    <ListItemButton key={item.to} component={NavLink} to={item.to} end={item.to === "/"} onClick={() => setOpen(false)}
      sx={{ borderRadius: 2, mx: 1, "&.active": { bgcolor: "action.selected", color: "primary.main" } }}>
      <ListItemIcon sx={{ color: "inherit", minWidth: 36 }}>{item.icon}</ListItemIcon>
      <ListItemText primary={item.label} />
    </ListItemButton>
  );
  const nav = (
    <Box sx={{ display: "flex", flexDirection: "column", height: "100%", py: 2 }} component="nav" aria-label="Main">
      <Typography sx={{ px: 3, pb: 2, fontWeight: 600 }}>Notification Console</Typography>
      <List sx={{ flex: 1 }}>{navItems.map(link)}</List>
      <Divider sx={{ my: 1 }} />
      {link({ to: "/profile", label: user.username, icon: <PersonIcon /> })}
      <ListItemButton sx={{ borderRadius: 2, mx: 1 }} onClick={async () => {
        try {
          await logout();
          navigate("/login");
        } catch (e) {
          notify(`Signing out failed: ${messageOf(e)}. You are still signed in.`, "error");
        }
      }}>
        <ListItemIcon sx={{ color: "inherit", minWidth: 36 }}><LogoutIcon /></ListItemIcon>
        <ListItemText primary="Sign out" />
      </ListItemButton>
    </Box>
  );
  return (
    <Box sx={{ display: "flex", minHeight: "100vh" }}>
      {wide ? (
        <Drawer variant="permanent" sx={{ width, flexShrink: 0, "& .MuiDrawer-paper": { width, boxSizing: "border-box" } }}>{nav}</Drawer>
      ) : (
        <>
          <AppBar position="fixed" color="default" elevation={0}>
            <Toolbar>
              <IconButton edge="start" aria-label="Open menu" onClick={() => setOpen(true)}><MenuIcon /></IconButton>
              <Typography sx={{ ml: 1 }}>Notification Console</Typography>
            </Toolbar>
          </AppBar>
          <Drawer open={open} onClose={() => setOpen(false)} sx={{ "& .MuiDrawer-paper": { width } }}>{nav}</Drawer>
        </>
      )}
      <Box component="main" sx={{ flex: 1, minWidth: 0, p: { xs: 2, md: 4 }, pt: { xs: 10, md: 4 }, maxWidth: 1240 }}>
        <Outlet context={user} />
      </Box>
    </Box>
  );
}
