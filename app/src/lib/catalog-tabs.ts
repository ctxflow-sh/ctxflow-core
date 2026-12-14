/** Tabs of the Catalog page; `consulted` is the default and has no `?tab=`. */
export const CATALOG_TABS = [
  { id: "consulted", label: "Consulted" },
  { id: "never-retrieved", label: "Never retrieved" },
] as const;
export type CatalogTab = (typeof CATALOG_TABS)[number]["id"];

/** The tab a `?tab=` value names; anything else is the default. */
export function catalogTabOf(value: unknown): CatalogTab {
  return CATALOG_TABS.find((t) => t.id === value)?.id ?? "consulted";
}
