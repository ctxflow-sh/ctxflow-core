<script setup lang="ts">
/**
 * Form of a model connection: all its fields to add one, only the key to replace the key of one. The key lives in the
 * form until it is sent and is cleared when the dialog closes.
 */
import { useMutation } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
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
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  createLlmConnectionMutation,
  updateLlmConnectionMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { LlmconnectionsConnectionBody as Connection } from "@/generated/api/types.gen";
import { useDialogSubmit } from "@/composables/useDialogSubmit";
import {
  MODEL_PROVIDER_LABELS,
  MODEL_PROVIDERS,
  type ModelProvider,
  isCompatible,
} from "@/lib/model-connections";

const props = defineProps<{
  projectId: string;
  /** The connection whose key is replaced; null to add one. */
  connection: Connection | null;
}>();
const emit = defineEmits<{ saved: [message: string] }>();
const open = defineModel<boolean>("open", { required: true });

const name = ref("");
const provider = ref<ModelProvider>("openai");
const baseUrl = ref("");
const apiKey = ref("");

const create = useMutation(createLlmConnectionMutation());
const update = useMutation(updateLlmConnectionMutation());
const saving = computed(() => create.isPending.value || update.isPending.value);

const compatible = computed(() =>
  isCompatible(props.connection?.provider ?? provider.value),
);
const incomplete = computed(() => {
  if (!compatible.value && apiKey.value.trim() === "") return true;
  if (props.connection !== null) return apiKey.value.trim() === "";
  return (
    name.value.trim() === "" ||
    (compatible.value && baseUrl.value.trim() === "")
  );
});

async function save(): Promise<string> {
  const target = props.connection;
  if (target !== null) {
    await update.mutateAsync({
      path: { projectId: props.projectId, connectionId: target.id },
      body: { apiKey: apiKey.value },
    });
    return `Key of "${target.name}" replaced.`;
  }
  const added = await create.mutateAsync({
    path: { projectId: props.projectId },
    body: {
      name: name.value,
      provider: provider.value,
      apiKey: apiKey.value,
      ...(compatible.value ? { baseUrl: baseUrl.value } : {}),
    },
  });
  return `"${added.name}" added. Test it to check the key.`;
}

const { error, submit } = useDialogSubmit({
  open,
  blocked: () => saving.value || incomplete.value,
  save,
  saved: (message) => emit("saved", message),
  fallback: "Could not save the connection.",
});

watch(open, (isOpen) => {
  name.value = "";
  provider.value = "openai";
  baseUrl.value = "";
  apiKey.value = "";
  error.value = "";
  if (!isOpen) {
    create.reset();
    update.reset();
  }
});
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent class="max-h-[90vh] overflow-y-auto">
      <form class="flex flex-col gap-4" @submit.prevent="submit">
        <DialogHeader>
          <DialogTitle>{{
            connection === null
              ? "Add a model connection"
              : `Replace the key of "${connection.name}"`
          }}</DialogTitle>
          <DialogDescription>
            The key is stored encrypted and is never shown again.
          </DialogDescription>
        </DialogHeader>
        <template v-if="connection === null">
          <div class="flex flex-col gap-1.75">
            <Label for="llm-connection-name">Name</Label>
            <Input
              id="llm-connection-name"
              v-model="name"
              maxlength="80"
              autocomplete="off"
              placeholder="OpenAI production"
              data-testid="llm-connection-name"
              :disabled="saving"
            />
          </div>
          <div class="flex flex-col gap-1.75">
            <Label for="llm-connection-provider">Provider</Label>
            <Select v-model="provider" :disabled="saving">
              <SelectTrigger
                id="llm-connection-provider"
                class="w-full"
                data-testid="llm-connection-provider"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem
                  v-for="p in MODEL_PROVIDERS"
                  :key="p"
                  :value="p"
                  :data-testid="`llm-connection-provider-${p}`"
                  >{{ MODEL_PROVIDER_LABELS[p] }}</SelectItem
                >
              </SelectContent>
            </Select>
          </div>
          <div v-if="compatible" class="flex flex-col gap-1.75">
            <Label for="llm-connection-base-url">Base URL</Label>
            <Input
              id="llm-connection-base-url"
              v-model="baseUrl"
              type="url"
              autocomplete="off"
              spellcheck="false"
              class="font-mono"
              placeholder="https://models.example.com/v1"
              aria-describedby="llm-connection-base-url-hint"
              data-testid="llm-connection-base-url"
              :disabled="saving"
            />
            <p
              id="llm-connection-base-url-hint"
              class="text-[13px] text-muted-foreground"
              data-testid="llm-connection-base-url-hint"
            >
              The address with its version path, such as
              <span class="font-mono [overflow-wrap:anywhere]"
                >https://models.example.com/v1</span
              >.<template v-if="provider === 'anthropic_compatible'">
                The Anthropic SDKs take it without
                <span class="font-mono">/v1</span>; here it has it.</template
              >
            </p>
          </div>
        </template>
        <div class="flex flex-col gap-1.75">
          <Label for="llm-connection-api-key">API key</Label>
          <Input
            id="llm-connection-api-key"
            v-model="apiKey"
            type="password"
            autocomplete="new-password"
            spellcheck="false"
            class="font-mono"
            :aria-describedby="
              compatible ? 'llm-connection-api-key-hint' : undefined
            "
            data-testid="llm-connection-api-key"
            :disabled="saving"
          />
          <p
            v-if="compatible && connection === null"
            id="llm-connection-api-key-hint"
            class="text-[13px] text-muted-foreground"
          >
            Leave empty if the server asks for none.
          </p>
        </div>
        <p
          v-if="error"
          role="alert"
          class="text-sm text-destructive"
          data-testid="llm-connection-error"
        >
          {{ error }}
        </p>
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            data-testid="llm-connection-cancel"
            @click="open = false"
            >Cancel</Button
          >
          <Button
            type="submit"
            :disabled="saving || incomplete"
            data-testid="llm-connection-save"
            >{{
              connection === null ? "Add connection" : "Replace key"
            }}</Button
          >
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>
