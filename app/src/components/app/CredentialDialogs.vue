<script setup lang="ts">
/**
 * The three dialogs of one credential kind, shared by the ingest keys and the service keys and
 * personal tokens: create (the form fields come in the `fields` slot), the secret shown once
 * (cannot be dismissed, only closed with "I have copied it") and the revoke confirmation. The
 * caller owns the state and the requests: this component only shows the dialogs and says what
 * the user did (`create`, `done`, `revoke`, `cancel-revoke`).
 */
import { computed } from "vue";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import SecretOnce from "@/components/app/SecretOnce.vue";

const props = defineProps<{
  /** A request of the caller is running: the buttons wait. */
  pending: boolean;
  createTitle: string;
  createDescription: string;
  /** The form is not valid yet: Create stays disabled. */
  createDisabled: boolean;
  /** Adds a Cancel button next to Create. */
  cancelable?: boolean;
  createTestid: string;
  /** The full secret just created; null while no secret is on screen. */
  secret: string | null;
  secretTitle: string;
  secretDoneTestid: string;
  /** `data-testid` of the secret and of its copy button, when the default secret box shows. */
  secretTestid?: string;
  secretCopyTestid?: string;
  /** Accessible name of the copy button of the default secret box. */
  secretCopyLabel?: string;
  /** Name of the credential to revoke; null while the confirmation is closed. */
  revokeName: string | null;
  revokeDescription: string;
  revokeTestid: string;
}>();
const emit = defineEmits<{
  create: [];
  /** The user closed the secret dialog: the caller drops the secret. */
  done: [];
  revoke: [];
  "cancel-revoke": [];
}>();
const createOpen = defineModel<boolean>("createOpen", { required: true });

const submitDisabled = computed(() => props.pending || props.createDisabled);
</script>

<template>
  <div class="contents">
    <Dialog v-model:open="createOpen">
      <DialogContent>
        <form class="flex flex-col gap-4" @submit.prevent="emit('create')">
          <DialogHeader>
            <DialogTitle>{{ createTitle }}</DialogTitle>
            <DialogDescription>{{ createDescription }}</DialogDescription>
          </DialogHeader>
          <slot name="fields" />
          <DialogFooter>
            <Button
              v-if="cancelable"
              type="button"
              variant="outline"
              @click="createOpen = false"
              >Cancel</Button
            >
            <Button
              type="submit"
              :data-testid="createTestid"
              :disabled="submitDisabled"
            >
              Create
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <Dialog :open="secret !== null">
      <DialogContent
        class="max-h-[90vh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-xl"
        :show-close-button="false"
        @escape-key-down.prevent
        @pointer-down-outside.prevent
        @interact-outside.prevent
      >
        <DialogHeader>
          <DialogTitle>{{ secretTitle }}</DialogTitle>
          <DialogDescription>
            Only a hash is stored: if you lose it, create a new one.
          </DialogDescription>
        </DialogHeader>
        <!-- The secret box by default; the ingest keys put their set-up here. -->
        <slot v-if="secret !== null" name="secret" :secret="secret">
          <SecretOnce
            :secret="secret"
            :testid="secretTestid ?? 'credential-secret'"
            :copy-testid="secretCopyTestid ?? 'credential-secret-copy'"
            :label="secretCopyLabel"
          />
        </slot>
        <DialogFooter>
          <slot name="secret-actions" />
          <Button :data-testid="secretDoneTestid" @click="emit('done')">
            I have copied it
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog
      :open="revokeName !== null"
      @update:open="(open) => !open && emit('cancel-revoke')"
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Revoke "{{ revokeName }}"?</DialogTitle>
          <DialogDescription>{{ revokeDescription }}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" @click="emit('cancel-revoke')"
            >Cancel</Button
          >
          <Button
            variant="destructive"
            :data-testid="revokeTestid"
            :disabled="pending"
            @click="emit('revoke')"
          >
            Revoke
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</template>
