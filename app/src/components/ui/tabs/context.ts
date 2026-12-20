import type { InjectionKey, Ref } from "vue";

/** Look of a tab strip: the default pill or the `underline` of the docks. */
export type TabsVariant = "default" | "underline";

/** Lets `TabsTrigger` pick up the `variant` of the `TabsList` that holds it. */
export const TABS_VARIANT_KEY: InjectionKey<Ref<TabsVariant>> =
  Symbol("tabsVariant");
