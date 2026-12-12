/*
 * ListPage (D5): every list and log. A DataTable with the filters and search
 * text in the URL (linkable, Back-able), a row "…" menu with delete last,
 * pagination, remembered column visibility (narrow-window defaults follow resizing) and an empty state.
 *
 *   <ListPage id="team-sources" title="Data sources" primaryAction={<Button>New source</Button>}
 *     caption="Data sources" columns={columns} data={sources} getRowId={(r) => r.id}
 *     rowLabel={(r) => r.name} facets={facets} search={{ label: "Search sources" }}
 *     rowActions={(r) => [{ label: "Open", render: <Link … /> }, { label: "Delete", danger: true, onSelect: … }]}
 *     onRowClick={(r) => record.open(r.id)}   // rows that open a RecordPage
 *     empty={{ icon: <Database />, title: "No data sources yet.", action: <Button>New source</Button> }} />
 *
 * Without `title` it renders only the list (for a list inside a tab or card).
 * For server-side filtering read the same URL state with useListFilters(facets)
 * and pass `manual` plus the already-filtered rows.
 */
import { ChevronDown, SlidersHorizontal } from "lucide-react";
import { Button } from "@/components/ui/button/button";
import styles from "./list-page.module.css";
import { type ReactNode, useState } from "react";
import { type DataTableColumn, DataTable, type DataTableProps } from "@/components/ui/data-table/data-table";
import { EmptyState } from "@/components/ui/empty-state/empty-state";
import { activeFilterCount, isFacetActive, type Facet, type FacetOption, type FilterValues, filterValuesFromSearchParams, filterValuesToSearchParams } from "@/components/ui/filter-bar/filter-bar";
import { Stack } from "@/components/ui/layout/layout";
import { PageHeader } from "@/components/ui/page-header/page-header";
import { NARROW_QUERY, useMediaQuery } from "@/lib/bitop-utils";
import { isUUID } from "@/lib/validation";
import { useSearchParams } from "@/lib/url-search";
import s from "../../pages/shared.module.css";
import { ActionMenu, type ActionItem } from "./action-menu";
import { RelativeTime } from "./relative-time";

/** The search-text URL parameter. */
export const SEARCH_PARAM = "q";

/** A server-side filter whose choices may still be loading or limited to one page. */
export function remoteSelect(id: string, label: string, placeholder: string, options: FacetOption[]) {
  return { id, label, type: "select" as const, placeholder, options, remote: true };
}

/** Facet values and search text from the URL, and setters that write them back (replacing history). */
export function useListFilters<T>(facets: Facet<T>[] = []) {
  const [params, setParams] = useSearchParams();
  // Keep the URL selection visible until its label resolves. Static enums
  // still reject unknown values through the registry's normal parser.
  const resolved = facets.map((facet) => {
    if (facet.type !== "select" || !("remote" in facet) || !facet.remote) return facet;
    const value = params.get(facet.id);
    if (!value || facet.options.some((option) => option.value === value)) return facet;
    const valid = facet.id === "team" ? /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(value) : isUUID(value);
    if (!valid) return facet;
    return { ...facet, options: [...facet.options, { value, label: value }] };
  });
  const values = filterValuesFromSearchParams(resolved, params);
  const query = params.get(SEARCH_PARAM) ?? "";
  const setValues = (next: FilterValues) => setParams((p) => filterValuesToSearchParams(facets, next, p));
  const setQuery = (next: string) =>
    setParams((p) => {
      const out = new URLSearchParams(p);
      if (next) out.set(SEARCH_PARAM, next);
      else out.delete(SEARCH_PARAM);
      return out;
    });
  return { values, setValues, query, setQuery, facets: resolved };
}

/** A sortable column showing a relative date. */
export function timeColumn<T>(id: string, header: string, get: (row: T) => string | null | undefined): DataTableColumn<T> {
  return {
    id,
    header,
    accessor: (row) => {
      const v = get(row);
      return v ? new Date(v) : null;
    },
    sortable: true,
    filterable: false,
    // One line: "3 hours ago" wrapping in a narrow column made rows twice as tall on a phone.
    cell: (row) => (
      <span className={s.nowrap}>
        <RelativeTime value={get(row)} />
      </span>
    ),
  };
}

function savedColumns(key: string): string[] | null {
  try {
    const parsed: unknown = JSON.parse(globalThis.localStorage?.getItem(key) ?? "null");
    return Array.isArray(parsed) && parsed.every((x) => typeof x === "string") ? (parsed as string[]) : null;
  } catch {
    return null; // storage unavailable or invalid: use the defaults
  }
}

/**
 * Hidden columns: the person's saved choice ("omp.columns.<id>"), otherwise the columns' defaults for the window's
 * current width. The narrow defaults follow the window, not only its width at first render, so a desktop window
 * shrunk to phone width hides the wide columns instead of leaving them scrolling under the sticky actions column.
 */
export function useColumnChoice<T>(id: string, columns: DataTableColumn<T>[]) {
  const key = `omp.columns.${id}`;
  const narrow = useMediaQuery(NARROW_QUERY);
  const [saved, setSaved] = useState<string[] | null>(() => savedColumns(key));
  const hidden = saved ?? columns.filter((c) => c.defaultHidden || (narrow && c.defaultHiddenNarrow)).map((c) => c.id);
  const choose = (next: string[]) => {
    setSaved(next);
    try {
      globalThis.localStorage?.setItem(key, JSON.stringify(next));
    } catch {
      /* ignore quota / privacy-mode errors */
    }
  };
  return [hidden, choose] as const;
}

export type ListEmpty = { icon?: ReactNode; title: ReactNode; description?: ReactNode; action?: ReactNode };

export type ListPageProps<T> = {
  /** Stable id: remembers the column choice (localStorage "omp.columns.<id>"). */
  id: string;
  /** Page heading; omit to render just the list (inside a tab or card). */
  title?: ReactNode;
  description?: ReactNode;
  primaryAction?: ReactNode;
  /** Alerts between the header and the list. */
  notices?: ReactNode;
  caption: string;
  columns: DataTableColumn<T>[];
  data: T[];
  getRowId: (row: T) => string;
  /** Names a row for its menu and checkbox. */
  rowLabel: (row: T) => string;
  facets?: Facet<T>[];
  /**
   * A search box synced to ?q= (in-memory over the columns' accessors unless `manual`). Its label is for screen
   * readers unless `showLabel`, which shows it above the box like the filters' labels.
   */
  search?: { label: string; placeholder?: string; showLabel?: boolean };
  /** The row "…" menu; destructive actions are placed last. */
  rowActions?: (row: T) => ActionItem[];
  /**
   * Clicking a row (or Enter on the focused row) opens it, usually its
   * RecordPage: `onRowClick={(r) => record.open(r.id)}`. Keep "View
   * details" in the row menu too.
   */
  onRowClick?: (row: T) => void;
  /** Shown when there are no rows at all. */
  empty?: ListEmpty;
  /** Rows per page (default 25). */
  pageSize?: number;
  loading?: boolean;
  error?: unknown;
  onRetry?: () => void;
  /** Rows are already filtered by the server (use useListFilters for the values). */
  manual?: boolean;
  /** Anything else DataTable takes (loadMore, cursor, selectable, bulkActions, toolbar…). */
  tableProps?: Partial<DataTableProps<T>>;
};

export function ListPage<T>({
  id,
  title,
  description,
  primaryAction,
  notices,
  caption,
  columns,
  data,
  getRowId,
  rowLabel,
  facets,
  search,
  rowActions,
  onRowClick,
  empty,
  pageSize = 25,
  loading,
  error,
  onRetry,
  manual,
  tableProps,
}: ListPageProps<T>) {
  const filters = useListFilters(facets);
  const [hiddenColumns, setHiddenColumns] = useColumnChoice(id, columns);
  const narrow = useMediaQuery(NARROW_QUERY);
  const [expanded, setExpanded] = useState(false);
  const count = activeFilterCount(filters.values);
  const compact = manual && filters.facets.length > 1;
  // Keep the first facet mounted even on phones so opening Filters never
  // swaps DataTable's search input for another one while someone is typing.
  // Keep active facets registered while collapsed so their chips and URL
  // values survive changes to search, including options loaded asynchronously.
  const shown = filters.facets
    .filter((f, i) => !compact || expanded || i === 0 || isFacetActive(filters.values[f.id]))
    .map((f): Facet<T> => {
      if (f.type !== "toggle" || f.multiple || !(narrow || compact || f.options.length > 3)) return f;
      return { ...f, type: "select", placeholder: f.allLabel ?? "Any", chip: true };
    });
  const hasQuery = Boolean(search && filters.query.trim());
  const applied = count + Number(hasQuery);
  const controls = [styles.rows, title && styles.surface, compact && styles.compact,
    compact && !expanded && styles.collapsed, compact && !narrow && styles.primary].filter(Boolean).join(" ");
  const firstUse = empty && !loading && !error && !data.length && !filters.query && !count
    && !tableProps?.cursor && !tableProps?.loadMore?.hasMore && !tableProps?.toolbar && !tableProps?.bulkActions;
  const table = firstUse ? (
    <EmptyState className={styles.firstUse} size={title ? "md" : "compact"} {...empty} action={primaryAction ? undefined : empty.action} />
  ) : (
    <DataTable<T>
      caption={caption}
      columns={columns}
      data={data}
      getRowId={getRowId}
      rowLabel={rowLabel}
      stack
      columnsMenu
      hiddenColumns={hiddenColumns}
      onHiddenColumnsChange={setHiddenColumns}
      facets={facets && shown}
      facetLabels={compact ? { group: "List filters" } : undefined}
      facetValues={filters.values}
      onFacetValuesChange={filters.setValues}
      filterable={Boolean(search)}
      filterLabel={search?.label}
      showFilterLabel={search?.showLabel ?? Boolean(compact && !narrow)}
      filterPlaceholder={search?.placeholder}
      filter={search ? filters.query : undefined}
      onFilterChange={search ? filters.setQuery : undefined}
      pageSize={tableProps?.loadMore || tableProps?.cursor ? undefined : pageSize}
      loading={loading}
      error={error}
      onRetry={onRetry}
      manual={manual}
      rowActions={rowActions ? (row) => <ActionMenu actions={rowActions(row)} label={`Actions for ${rowLabel(row)}`} /> : undefined}
      onRowClick={onRowClick}
      // The row's button (in its row header) is named like its menu and checkbox.
      rowClickLabel={onRowClick ? rowLabel : undefined}
      empty={empty ? <EmptyState size="compact" icon={empty.icon} title={empty.title} description={empty.description} action={empty.action} /> : undefined}
      noResults={applied ? (
        <EmptyState size="compact" className={styles.noMatches} title={hasQuery
          ? `No results for “${filters.query.trim()}”${count ? " with these filters" : ""}.`
          : "No rows match these filters."}
          action={<Button size="sm" variant="secondary" onClick={() => count ? filters.setValues({}) : filters.setQuery("")}>
            {count ? hasQuery ? "Search without filters" : "Reset filters" : "Clear search"}
          </Button>} />
      ) : undefined}
      className={controls}
      {...tableProps}
      toolbar={compact ? (
        <>
          <Button variant="secondary" size="sm" aria-expanded={expanded} onClick={(event) => {
            setExpanded(!expanded);
            // The controls precede the table actions in the registry's DOM.
            // Move keyboard users into the new row without opening a phone keyboard.
            if (!expanded && event.detail === 0) {
              const bar = event.currentTarget.closest('[aria-label="List filters"]');
              requestAnimationFrame(() => {
                const labels = bar?.querySelectorAll(":scope > :first-child > div > span[id]");
                labels?.[narrow ? 0 : 1]?.parentElement?.querySelector<HTMLElement>("input:not([type=hidden]), button")?.focus();
              });
            }
          }}>
            <SlidersHorizontal aria-hidden /> Filters{applied > 0 && ` (${applied})`} <ChevronDown aria-hidden className={expanded ? styles.up : undefined} />
          </Button>
          {tableProps?.toolbar}
        </>
      ) : tableProps?.toolbar}
    />
  );
  if (title === undefined) return table;
  return (
    <Stack gap={6} className={s.page}>
      <PageHeader title={title} description={description} actions={primaryAction} />
      {notices}
      {table}
    </Stack>
  );
}
