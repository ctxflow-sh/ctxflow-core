import type { InjectionKey, Ref } from "vue";

/** Density of a table: `dense` is the compact look (32 px head, 13 px cells). */
export type TableSize = "default" | "dense";

/** Lets the parts of a table pick up the `size` of the `Table` that holds them. */
export const TABLE_SIZE_KEY: InjectionKey<Ref<TableSize>> = Symbol("tableSize");
