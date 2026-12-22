import { defineComponent, h } from "vue";
import { toast } from "vue-sonner";

/** Shows a short success notice that carries a test id (the stock toast has none). */
export function notice(text: string, testid: string): void {
  toast.custom(
    defineComponent({
      render: () =>
        h(
          "div",
          {
            role: "status",
            "data-testid": testid,
            class:
              "w-full rounded-md border border-border bg-popover px-4 py-3 text-sm text-popover-foreground shadow-md",
          },
          text,
        ),
    }),
  );
}
