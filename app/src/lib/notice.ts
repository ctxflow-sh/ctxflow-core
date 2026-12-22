import { defineComponent, h } from "vue";
import { toast } from "vue-sonner";

interface Notice {
  text: string;
  testid: string;
}

/** Notices asked for before the app (and its toaster) was mounted: a toast published with no toaster is lost. */
const pending: Notice[] = [];
let ready = false;

function show({ text, testid }: Notice): void {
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

/** Shows a short success notice that carries a test id (the stock toast has none); held until the toaster is mounted. */
export function notice(text: string, testid: string): void {
  if (ready) show({ text, testid });
  else pending.push({ text, testid });
}

/** Called once the toaster is mounted: shows the held notices and shows the next ones at once. */
export function flushNotices(): void {
  ready = true;
  for (const n of pending.splice(0)) show(n);
}
