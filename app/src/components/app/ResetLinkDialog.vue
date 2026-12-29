<script setup lang="ts">
/**
 * The password reset link an instance admin created for a member: the link in a read-only field with a Copy
 * button. Presentational: the parent makes the request and passes what came back (`url`, or `error`).
 */
import { Loader2Icon } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { copyText } from "@/lib/clipboard";

defineProps<{
  /** Email of the member the link is for. */
  email: string;
  /** The link, once created. */
  url: string | null;
  /** What to tell the user when the link could not be created. */
  error: string | null;
  loading: boolean;
}>();
const open = defineModel<boolean>("open", { required: true });
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent data-testid="reset-link-dialog">
      <DialogHeader>
        <DialogTitle>Password reset link</DialogTitle>
        <DialogDescription>
          Send this link to {{ email }}. They set a new password with it, and
          every other session of theirs ends.
        </DialogDescription>
      </DialogHeader>
      <Loader2Icon v-if="loading" class="animate-spin" aria-label="Loading" />
      <p
        v-else-if="error !== null"
        role="alert"
        class="text-sm text-destructive"
        data-testid="reset-link-error"
      >
        {{ error }}
      </p>
      <div v-else-if="url !== null" class="flex flex-col gap-2">
        <div class="flex items-center gap-2">
          <Input
            size="sm"
            readonly
            aria-label="Password reset link"
            class="font-mono text-xs"
            data-testid="reset-link-url"
            :model-value="url"
          />
          <Button
            type="button"
            variant="outline"
            size="sm"
            data-testid="reset-link-copy"
            @click="copyText(url)"
            >Copy</Button
          >
        </div>
        <p class="text-xs text-muted-foreground">
          Expires in 30 minutes. Works once.
        </p>
      </div>
      <DialogFooter>
        <Button type="button" variant="outline" @click="open = false"
          >Close</Button
        >
      </DialogFooter>
    </DialogContent>
  </Dialog>
</template>
