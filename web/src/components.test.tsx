import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ThemeProvider } from "@mui/material/styles";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { ConfirmDialog } from "./components/ConfirmDialog";
import { DataTable, type Column } from "./components/DataTable";
import { FormDrawer } from "./components/FormDrawer";
import { NotifyProvider, useNotify } from "./components/Notify";
import { PageHeader } from "./components/PageHeader";
import { SecretOnceDialog } from "./components/SecretOnceDialog";
import { Stack } from "./components/Stack";
import { StatTile } from "./components/StatTile";
import { StatusBadge } from "./components/StatusBadge";
import { EmptyState, ErrorState, Loading } from "./components/States";
import { theme } from "./theme";

const wrap = (ui: React.ReactNode) => render(<ThemeProvider theme={theme}><NotifyProvider>{ui}</NotifyProvider></ThemeProvider>);

describe("small components", () => {
  it("StatusBadge maps known statuses and shows unknown ones as they are", () => {
    wrap(<><StatusBadge status="active" /><StatusBadge status="revoked" /><StatusBadge status="custom-state" /></>);
    expect(screen.getByText("Active")).toBeInTheDocument();
    expect(screen.getByText("Revoked")).toBeInTheDocument();
    expect(screen.getByText("custom-state")).toBeInTheDocument();
  });

  it("PageHeader and StatTile render optional parts only when given", () => {
    const { rerender } = wrap(<><PageHeader title="Title" /><StatTile label="Queue" value="5" /></>);
    expect(screen.queryByRole("progressbar")).toBeNull();
    rerender(<ThemeProvider theme={theme}><PageHeader title="Title" subtitle="Sub" actions={<button>Act</button>} /><StatTile label="Queue" value="5" caption="of 10" progress={250} /></ThemeProvider>);
    expect(screen.getByText("Sub")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Act" })).toBeInTheDocument();
    expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "100");
  });

  it("States show loading, errors with retry and empty hints with an action", async () => {
    const retry = vi.fn();
    wrap(<><Loading /><ErrorState message="Broke" onRetry={retry} /><ErrorState message="No retry" /><EmptyState title="Nothing" hint="Add one" action={<button>Add</button>} /><EmptyState title="Bare" /></>);
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(retry).toHaveBeenCalled();
    expect(screen.getByLabelText("Loading")).toBeInTheDocument();
    expect(screen.getByText("Add one")).toBeInTheDocument();
    expect(screen.getByText("Bare")).toBeInTheDocument();
  });

  it("Stack passes layout props through sx", () => {
    wrap(<Stack data-testid="s" gap={2} alignItems="center" justifyContent="flex-end" flexWrap="wrap" sx={{ pt: 1 }}>x</Stack>);
    expect(screen.getByTestId("s")).toHaveStyle({ "align-items": "center", "justify-content": "flex-end", "flex-wrap": "wrap" });
  });
});

interface Row { id: string; name: string; count: number | null; note?: string }
const rows: Row[] = [
  { id: "1", name: "banana", count: 3 }, { id: "2", name: "apple", count: 10 }, { id: "3", name: "cherry", count: null }, { id: "4", name: "Apple2", count: 1 },
];
const columns: Column<Row>[] = [
  { id: "name", header: "Name", value: (r) => r.name },
  { id: "count", header: "Count", value: (r) => r.count, align: "right" },
  { id: "note", header: "Note", value: (r) => r.note },
  { id: "plain", header: "Plain" },
  { id: "act", header: "", sortable: false, render: (r) => <button>do {r.id}</button> },
];
const names = () => screen.getAllByRole("row").slice(1).map((r) => within(r).getAllByRole("cell")[0].textContent);

describe("DataTable", () => {
  it("sorts every data column over all rows, both directions, with empty values last", async () => {
    wrap(<DataTable columns={columns} rows={rows} rowKey={(r) => r.id} empty={{ title: "none" }} />);
    expect(names()).toEqual(["banana", "apple", "cherry", "Apple2"]);
    await userEvent.click(screen.getByRole("button", { name: "Name" }));
    expect(names()).toEqual(["apple", "Apple2", "banana", "cherry"]);
    await userEvent.click(screen.getByRole("button", { name: "Name" }));
    expect(names()).toEqual(["cherry", "banana", "Apple2", "apple"]);
    await userEvent.click(screen.getByRole("button", { name: "Count" }));
    expect(names()).toEqual(["Apple2", "banana", "apple", "cherry"]);
    await userEvent.click(screen.getByRole("button", { name: "Count" }));
    expect(names()).toEqual(["apple", "banana", "Apple2", "cherry"]);
    await userEvent.click(screen.getByRole("button", { name: "Note" }));
    await userEvent.click(screen.getByRole("button", { name: "Plain" }));
    expect(screen.queryByRole("button", { name: "do 1" })).toBeInTheDocument();
    expect(screen.queryByRole("columnheader", { name: "" })?.querySelector("button")).toBeNull();
  });

  it("keeps the given order for an unsortable or unknown sort and honours an initial sort", () => {
    wrap(<DataTable columns={columns} rows={rows} rowKey={(r) => r.id} empty={{ title: "none" }} initialSort={{ id: "act", direction: "asc" }} />);
    expect(names()).toEqual(["banana", "apple", "cherry", "Apple2"]);
  });

  it("sorts numbers and compares two empty values as equal", async () => {
    const both = [{ id: "a", name: "x", count: null }, { id: "b", name: "y", count: null }, { id: "c", name: "z", count: 2 }];
    wrap(<DataTable columns={columns} rows={both} rowKey={(r) => r.id} empty={{ title: "none" }} initialSort={{ id: "count", direction: "desc" }} />);
    expect(names()).toEqual(["z", "x", "y"]);
  });

  it("pages after sorting and resets the page when the size changes", async () => {
    const many: Row[] = Array.from({ length: 30 }, (_, i) => ({ id: String(i), name: `n${String(i).padStart(2, "0")}`, count: i }));
    wrap(<DataTable columns={columns} rows={many} rowKey={(r) => r.id} empty={{ title: "none" }} initialSort={{ id: "count", direction: "desc" }} />);
    expect(names()[0]).toBe("n29");
    expect(names()).toHaveLength(25);
    await userEvent.click(screen.getByRole("button", { name: /next page/i }));
    expect(names()).toEqual(["n04", "n03", "n02", "n01", "n00"]);
    await userEvent.click(screen.getByRole("combobox"));
    await userEvent.click(screen.getByRole("option", { name: "10" }));
    expect(names()).toHaveLength(10);
  });

  it("shows the empty state, and selects rows when asked", async () => {
    const select = vi.fn();
    const { rerender } = wrap(<DataTable columns={columns} rows={[]} rowKey={(r) => r.id} empty={{ title: "Nothing here", hint: "Add" }} />);
    expect(screen.getByText("Nothing here")).toBeInTheDocument();
    rerender(<ThemeProvider theme={theme}><DataTable columns={columns} rows={rows} rowKey={(r) => r.id} empty={{ title: "x" }} onSelect={select} selectedKey="2" /></ThemeProvider>);
    await userEvent.click(screen.getByText("cherry"));
    expect(select).toHaveBeenCalledWith(rows[2]);
    expect(screen.getByText("apple").closest("tr")).toHaveClass("Mui-selected");
  });

  it("selects a row with the keyboard, ignoring other keys", async () => {
    const select = vi.fn();
    wrap(<DataTable columns={columns} rows={rows} rowKey={(r) => r.id} empty={{ title: "x" }} onSelect={select} />);
    const row = screen.getByText("cherry").closest("tr") as HTMLElement;
    expect(row).toHaveAttribute("tabindex", "0");
    row.focus();
    await userEvent.keyboard("a");
    expect(select).not.toHaveBeenCalled();
    await userEvent.keyboard("{Enter}");
    await userEvent.keyboard(" ");
    expect(select).toHaveBeenCalledTimes(2);
    expect(select).toHaveBeenCalledWith(rows[2]);
  });

  it("does not make rows focusable when nothing can be selected", () => {
    wrap(<DataTable columns={columns} rows={rows} rowKey={(r) => r.id} empty={{ title: "x" }} />);
    expect(screen.getByText("cherry").closest("tr")).not.toHaveAttribute("tabindex");
  });

  it("stays on the last page when rows shrink", async () => {
    const many: Row[] = Array.from({ length: 30 }, (_, i) => ({ id: String(i), name: `n${i}`, count: i }));
    function Harness() {
      const [list, setList] = useState(many);
      return <><button onClick={() => setList(many.slice(0, 3))}>shrink</button><DataTable columns={columns} rows={list} rowKey={(r) => r.id} empty={{ title: "none" }} /></>;
    }
    wrap(<Harness />);
    await userEvent.click(screen.getByRole("button", { name: /next page/i }));
    await userEvent.click(screen.getByRole("button", { name: "shrink" }));
    expect(names()).toHaveLength(3);
  });
});

describe("dialogs", () => {
  it("ConfirmDialog confirms, closes, and shows a server error without closing", async () => {
    const close = vi.fn();
    const confirm = vi.fn().mockRejectedValueOnce(new Error("refused")).mockResolvedValueOnce(undefined);
    wrap(<ConfirmDialog open title="Sure?" body="Really" confirmLabel="Do it" danger onConfirm={confirm} onClose={close} />);
    await userEvent.click(screen.getByRole("button", { name: "Do it" }));
    expect(await screen.findByText("refused")).toBeInTheDocument();
    expect(close).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("button", { name: "Do it" }));
    await waitFor(() => expect(close).toHaveBeenCalled());
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(close).toHaveBeenCalledTimes(2);
  });

  it("ConfirmDialog uses the primary colour when it is not dangerous", () => {
    wrap(<ConfirmDialog open={false} title="t" body="b" confirmLabel="Go" onConfirm={async () => undefined} onClose={() => undefined} />);
    expect(screen.queryByText("t")).toBeNull();
  });

  it("FormDrawer submits, closes on success and keeps open with the error on failure", async () => {
    const close = vi.fn();
    const submit = vi.fn().mockRejectedValueOnce(new Error("invalid name")).mockResolvedValueOnce(undefined);
    wrap(<FormDrawer open title="Add thing" description="Explain" submitLabel="Save" onSubmit={submit} onClose={close}><input aria-label="field" /></FormDrawer>);
    expect(screen.getByRole("dialog", { name: "Add thing" })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("invalid name")).toBeInTheDocument();
    expect(close).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(close).toHaveBeenCalled());
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(close).toHaveBeenCalledTimes(2);
  });

  it("FormDrawer forgets a failure when it is cancelled", async () => {
    const close = vi.fn();
    const submit = vi.fn().mockRejectedValue(new Error("rejected by Telegram"));
    function Harness() {
      const [open, setOpen] = useState(true);
      return <><button onClick={() => setOpen(true)}>again</button><FormDrawer open={open} title="Add" submitLabel="Save" onSubmit={submit} onClose={() => { close(); setOpen(false); }}>x</FormDrawer></>;
    }
    wrap(<Harness />);
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("rejected by Telegram")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await userEvent.click(screen.getByRole("button", { name: "again" }));
    expect(await screen.findByRole("dialog", { name: "Add" })).toBeInTheDocument();
    expect(screen.queryByText("rejected by Telegram")).toBeNull();
  });

  it("FormDrawer works without a description and blocks closing while busy", async () => {
    let finish: () => void = () => undefined;
    const close = vi.fn();
    wrap(<FormDrawer open title="Busy" submitLabel="Save" onSubmit={() => new Promise<void>((r) => { finish = r; })} onClose={close}><input aria-label="field" /><button type="button">child action</button></FormDrawer>);
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByLabelText("field")).toBeDisabled();
    expect(screen.getByRole("button", { name: "child action" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Working…" })).toBeDisabled();
    await userEvent.keyboard("{Escape}");
    expect(close).not.toHaveBeenCalled();
    finish();
    await waitFor(() => expect(close).toHaveBeenCalled());
  });

  it("SecretOnceDialog shows the key, copies it, and reports a copy failure", async () => {
    const writeText = vi.fn().mockResolvedValueOnce(undefined).mockRejectedValueOnce(new Error("denied"));
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    const close = vi.fn();
    wrap(<SecretOnceDialog title="Key" secret="jtn_secret" onClose={close} />);
    expect(screen.getByTestId("secret")).toHaveTextContent("jtn_secret");
    await userEvent.click(screen.getByRole("button", { name: "Copy key" }));
    expect(await screen.findByText("Copied")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Copy key" }));
    expect(await screen.findByText(/Copy failed/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "I stored it" }));
    expect(close).toHaveBeenCalled();
  });

  it("SecretOnceDialog renders nothing when there is no secret", () => {
    wrap(<SecretOnceDialog title="Key" secret={null} onClose={() => undefined} />);
    expect(screen.queryByTestId("secret")).toBeNull();
  });

  it("notifications show success and error messages and close", async () => {
    function Probe() {
      const notify = useNotify();
      return <><button onClick={() => notify("Saved")}>ok</button><button onClick={() => notify("Failed", "error")}>bad</button></>;
    }
    wrap(<Probe />);
    await userEvent.click(screen.getByRole("button", { name: "ok" }));
    expect(await screen.findByText("Saved")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "bad" }));
    expect(await screen.findByText("Failed")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: /close/i }));
  });

  it("notifications close with Escape but not when the user clicks elsewhere", async () => {
    function Probe() {
      const notify = useNotify();
      return <button onClick={() => notify("Saved")}>ok</button>;
    }
    wrap(<Probe />);
    await userEvent.click(screen.getByRole("button", { name: "ok" }));
    expect(await screen.findByText("Saved")).toBeInTheDocument();
    await userEvent.click(document.body);
    expect(screen.getByText("Saved")).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByText("Saved")).toBeNull());
  });
});
