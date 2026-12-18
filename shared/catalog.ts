import type { z } from "zod";
import type { pageOutput } from "./conventions";
export type CatalogPage<T> = z.infer<
  ReturnType<typeof pageOutput<z.ZodType<T>>>
>;
