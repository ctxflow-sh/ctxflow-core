/** The facts of one pipeline step, shared by the run page and the provenance graph. */
import { z } from "zod";
import { isoDateTime } from "./conventions";

/** An ISO 8601 time, or `""` for a step with no start time (the ingest stores none when the span has none). */
export const isoOrEmpty = isoDateTime.or(z.literal(""));
