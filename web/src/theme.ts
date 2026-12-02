import { createTheme } from "@mui/material/styles";

// One dark teal theme for the whole console; components take their look from here, not from per-page styles.
export const theme = createTheme({
  palette: {
    mode: "dark",
    primary: { main: "#38d9a9", contrastText: "#04130e" },
    secondary: { main: "#4dabf7" },
    success: { main: "#51cf66" },
    warning: { main: "#fcc419" },
    error: { main: "#ff6b6b" },
    background: { default: "#101214", paper: "#1a1d21" },
    divider: "#2e3338",
    text: { primary: "#dde4ec", secondary: "#8a96a4" },
  },
  shape: { borderRadius: 8 },
  typography: {
    fontFamily: 'Roboto, -apple-system, "Segoe UI", system-ui, sans-serif',
    h5: { fontWeight: 600 },
    h6: { fontWeight: 600 },
    button: { textTransform: "none", fontWeight: 500 },
  },
  components: {
    MuiPaper: { defaultProps: { variant: "outlined" }, styleOverrides: { root: { backgroundImage: "none" } } },
    MuiButton: { defaultProps: { disableElevation: true } },
    MuiTableCell: { styleOverrides: { head: { color: "#8a96a4", fontWeight: 500, whiteSpace: "nowrap" } } },
    MuiChip: { styleOverrides: { root: { borderRadius: 6 } } },
  },
});
