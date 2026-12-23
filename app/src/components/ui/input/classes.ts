/** The look of a text field, shared by {@link Input} and the inputs that another primitive renders. */
export const inputClass = [
  "file:text-foreground placeholder:text-placeholder selection:bg-primary selection:text-primary-foreground border-input h-10 data-[size=sm]:h-8 w-full min-w-0 rounded-md border bg-transparent px-3 py-2.25 text-base shadow-xs transition-[color,box-shadow] outline-none file:inline-flex file:h-7 file:border-0 file:bg-transparent file:text-sm file:font-medium disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 md:text-sm",
  "focus-visible:border-ring focus-visible:ring-ring/30 focus-visible:ring-3",
  "aria-invalid:ring-destructive/20 dark:aria-invalid:ring-destructive/40 aria-invalid:border-destructive",
];
