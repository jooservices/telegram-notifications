import type { ReactNode } from "react";
import type { Resource } from "../api/useResource";
import { DataTable, type Column } from "./DataTable";
import { ErrorState, Loading } from "./States";
import { PageHeader } from "./PageHeader";

interface Props<T> {
  title: string;
  subtitle?: string;
  actions?: ReactNode;
  resource: Resource<T[]>;
  columns: Column<T>[];
  rowKey: (row: T) => string;
  empty: { title: string; hint?: string };
  /** Content shown between the header and the table. */
  above?: ReactNode;
  /** Content shown after the table; also where a page mounts its drawers and dialogs. */
  below?: ReactNode;
  selectedKey?: string;
  onSelect?: (row: T) => void;
  initialSort?: { id: string; direction: "asc" | "desc" };
}

// The template every list page extends: header, then loading, error, empty or the sortable table.
export function ResourcePage<T>({ title, subtitle, actions, resource, columns, rowKey, empty, above, below, selectedKey, onSelect, initialSort }: Props<T>) {
  return (
    <>
      <PageHeader title={title} subtitle={subtitle} actions={actions} />
      {above}
      {resource.error && <ErrorState message={resource.error} onRetry={resource.reload} />}
      {!resource.error && !resource.data && <Loading />}
      {resource.data && (
        <DataTable columns={columns} rows={resource.data} rowKey={rowKey} empty={empty} selectedKey={selectedKey} onSelect={onSelect} initialSort={initialSort} />
      )}
      {below}
    </>
  );
}
