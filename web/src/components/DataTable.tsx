import { useMemo, useState, type KeyboardEvent, type ReactNode } from "react";
import Paper from "@mui/material/Paper";
import Table from "@mui/material/Table";
import TableBody from "@mui/material/TableBody";
import TableCell from "@mui/material/TableCell";
import TableContainer from "@mui/material/TableContainer";
import TableHead from "@mui/material/TableHead";
import TablePagination from "@mui/material/TablePagination";
import TableRow from "@mui/material/TableRow";
import TableSortLabel from "@mui/material/TableSortLabel";
import { EmptyState } from "./States";

export type SortValue = string | number | null | undefined;

export interface Column<T> {
  id: string;
  header: string;
  /** Value used for sorting and, without render, for display. */
  value?: (row: T) => SortValue;
  render?: (row: T) => ReactNode;
  /** Action columns turn sorting off; every data column sorts. */
  sortable?: boolean;
  align?: "left" | "right";
}

interface Props<T> {
  columns: Column<T>[];
  rows: T[];
  rowKey: (row: T) => string;
  empty: { title: string; hint?: string };
  selectedKey?: string;
  onSelect?: (row: T) => void;
  initialSort?: { id: string; direction: "asc" | "desc" };
}

function compare(a: SortValue, b: SortValue): number {
  if (typeof a === "number" && typeof b === "number") return a - b;
  return String(a).localeCompare(String(b), undefined, { numeric: true, sensitivity: "base" });
}

// Rows are sorted over the whole result first and only then cut into pages.
export function DataTable<T>({ columns, rows, rowKey, empty, selectedKey, onSelect, initialSort }: Props<T>) {
  const [sort, setSort] = useState(initialSort);
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(25);
  const sorted = useMemo(() => {
    const column = columns.find((c) => c.id === sort?.id);
    if (!column?.value || !sort) return rows;
    const value = column.value;
    const factor = sort.direction === "asc" ? 1 : -1;
    // Empty values stay at the bottom in both directions.
    return [...rows].sort((a, b) => {
      const left = value(a);
      const right = value(b);
      if (left == null || right == null) return Number(left == null) - Number(right == null);
      return factor * compare(left, right);
    });
  }, [rows, columns, sort]);
  const lastPage = Math.max(0, Math.ceil(sorted.length / pageSize) - 1);
  const visible = sorted.slice(Math.min(page, lastPage) * pageSize, (Math.min(page, lastPage) + 1) * pageSize);

  if (rows.length === 0) return <Paper><EmptyState {...empty} /></Paper>;
  return (
    <Paper>
      <TableContainer>
        <Table size="small">
          <TableHead>
            <TableRow>
              {columns.map((c) => (
                <TableCell key={c.id} align={c.align} sortDirection={sort?.id === c.id ? sort.direction : false}>
                  {c.sortable === false ? c.header : (
                    <TableSortLabel
                      active={sort?.id === c.id}
                      direction={sort?.id === c.id ? sort.direction : "asc"}
                      onClick={() => setSort({ id: c.id, direction: sort?.id === c.id && sort.direction === "asc" ? "desc" : "asc" })}
                    >
                      {c.header}
                    </TableSortLabel>
                  )}
                </TableCell>
              ))}
            </TableRow>
          </TableHead>
          <TableBody>
            {visible.map((row) => (
              <TableRow
                key={rowKey(row)}
                hover
                selected={selectedKey === rowKey(row)}
                onClick={onSelect && (() => onSelect(row))}
                tabIndex={onSelect ? 0 : undefined}
                onKeyDown={onSelect ? (event: KeyboardEvent<HTMLTableRowElement>) => {
                  if (event.key === "Enter" || event.key === " ") {
                    event.preventDefault();
                    onSelect(row);
                  }
                } : undefined}
                sx={onSelect ? { cursor: "pointer" } : undefined}
              >
                {columns.map((c) => (
                  <TableCell key={c.id} align={c.align}>{c.render ? c.render(row) : (c.value?.(row) ?? "")}</TableCell>
                ))}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </TableContainer>
      <TablePagination
        component="div"
        count={sorted.length}
        page={Math.min(page, lastPage)}
        rowsPerPage={pageSize}
        rowsPerPageOptions={[10, 25, 50]}
        onPageChange={(_, next) => setPage(next)}
        onRowsPerPageChange={(e) => { setPageSize(Number(e.target.value)); setPage(0); }}
      />
    </Paper>
  );
}
