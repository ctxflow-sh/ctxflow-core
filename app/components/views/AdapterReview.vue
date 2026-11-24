<script setup lang="ts">
/** Review of a draft before publishing: digest, diff against the latest published version, notes. */
import { Download, ShieldCheck } from "@lucide/vue";
import type { AdapterVersion } from "#shared/adapters";
import CodeBlock from "@/components/views/CodeBlock.vue";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { diffLines, pretty, type DiffKind } from "@/lib/adapters";

const props = defineProps<{
  draft: AdapterVersion;
  /** Latest published version to diff against; null for a first version. */
  current: AdapterVersion | null;
  /** `keyId` of the deployment signing key; null when it has none. */
  keyId: string | null;
  publishing: boolean;
}>();
defineEmits<{ back: []; publish: [] }>();

const name = computed(() => String(props.draft.document.name));
const version = computed(() => String(props.draft.document.version));
const kind = computed(() => String(props.draft.document.kind));
const viewCmd = computed(
  () =>
    `docker run --rm -v "$PWD/adapters:/adapters:ro" -e CTXFLOW_WORKER_OBSERVE_ADAPTERS_DIR=/adapters \\\n  ctxflow-edge-worker observe index --print-view --adapter ${name.value}`,
);

/** Downloads the reviewed document as the `<name>.yaml` file the worker reads in local mode. */
function download(): void {
  const url = URL.createObjectURL(
    new Blob([pretty(props.draft.document)], { type: "text/yaml" }),
  );
  const link = document.createElement("a");
  link.href = url;
  link.download = `${name.value}.yaml`;
  link.click();
  URL.revokeObjectURL(url);
}

const view = computed(() => {
  const v = props.draft.document.view;
  return typeof v === "string" ? v : null;
});
const diff = computed(() =>
  diffLines(
    props.current ? pretty(props.current.document) : "",
    pretty(props.draft.document),
  ),
);
const added = computed(() => diff.value.filter((d) => d.kind === "add").length);
const removed = computed(
  () => diff.value.filter((d) => d.kind === "del").length,
);

const DOT: Record<DiffKind, string> = {
  add: "bg-success/10 text-foreground",
  del: "bg-destructive/10 text-foreground line-through decoration-destructive/40",
  same: "text-muted-foreground",
};
const SIGN: Record<DiffKind, string> = { add: "+", del: "-", same: " " };
</script>

<template>
  <div
    class="rounded-lg border border-border bg-card"
    data-testid="adapter-review"
  >
    <div
      class="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-border p-4"
    >
      <div>
        <p class="text-sm font-medium">
          Publish <code class="font-mono">{{ name }}</code> version
          {{ version }}
        </p>
        <p class="mt-0.5 text-xs text-muted-foreground">
          You publish exactly this content. If the draft changes before you
          confirm, the publish is refused.
        </p>
      </div>
      <dl class="ml-auto grid grid-cols-[auto_auto] gap-x-3 gap-y-0.5 text-xs">
        <dt class="text-muted-foreground">Draft</dt>
        <dd class="font-mono" data-testid="review-draft-id">
          {{ draft.id }}
        </dd>
        <dt class="text-muted-foreground">Digest</dt>
        <dd class="font-mono" data-testid="review-digest">
          {{ draft.digest }}
        </dd>
        <dt class="text-muted-foreground">Will be</dt>
        <dd class="font-mono" data-testid="review-config-version">
          {{ name }}@{{ version }}+{{ draft.digest }}
        </dd>
      </dl>
    </div>

    <div class="p-4">
      <div class="mb-2 flex flex-wrap items-center gap-2 text-sm">
        <template v-if="current">
          <span class="font-medium">Changes against</span>
          <code class="font-mono text-xs">{{ current.configVersion }}</code>
        </template>
        <span v-else class="font-medium" data-testid="review-first-version"
          >First version: everything is new</span
        >
        <Badge variant="soft" data-testid="diff-added">+{{ added }}</Badge>
        <Badge variant="destructive" data-testid="diff-removed"
          >-{{ removed }}</Badge
        >
      </div>
      <pre
        class="max-h-80 overflow-auto rounded-md border border-border bg-background py-2 font-mono text-xs leading-5"
        data-testid="diff-view"
      ><template v-for="(d, i) in diff" :key="i"><span :class="['block px-3 whitespace-pre', DOT[d.kind]]" :data-diff="d.kind">{{ SIGN[d.kind] }} {{ d.text }}</span></template></pre>
    </div>

    <div class="grid gap-4 border-t border-border p-4 md:grid-cols-2">
      <Alert
        v-if="kind === 'index'"
        status="info"
        data-testid="review-view-note"
      >
        <div data-slot="alert-description" class="text-[13px]">
          <p class="font-medium">This is an index adapter: one step is yours</p>
          <p class="mt-1 text-muted-foreground">
            The worker reads the view
            <code v-if="view" class="font-mono text-foreground">{{
              view
            }}</code><template v-else>the adapter names</template>, and it must
            exist before the worker applies version {{ version }}. The customer
            reviews and creates it in their own database. Generate the SQL with:
          </p>
          <ol class="mt-2 list-decimal pl-5 text-muted-foreground">
            <li>
              Save the reviewed document as
              <code class="font-mono text-foreground"
                >adapters/{{ name }}.yaml</code
              >
              (JSON is valid YAML).
              <Button
                variant="outline"
                size="xs"
                type="button"
                class="ml-1"
                data-testid="review-download-document"
                @click="download"
                ><Download /> Download</Button
              >
            </li>
            <li>The worker reads local files for this command; run:</li>
          </ol>
          <CodeBlock
            :code="viewCmd"
            testid="review-print-view"
            class="mt-2 rounded-md"
          />
          <p class="mt-2 text-xs text-muted-foreground">
            Details in the
            <NuxtLink
              to="/docs/quickstart#observer-index"
              class="underline underline-offset-2"
              data-testid="review-view-guide"
              >index observer guide</NuxtLink
            >.
          </p>
          <p class="mt-2 text-xs text-muted-foreground">
            At level N2 the view also exposes
            <code class="font-mono">text_hash</code>. Source adapters need no
            view: this note does not show for them.
          </p>
        </div>
      </Alert>
      <Alert status="success" data-testid="review-signing-note">
        <div data-slot="alert-description" class="text-[13px]">
          <p class="font-medium">Signed and frozen</p>
          <p class="mt-1 text-muted-foreground">
            Ed25519
            <template v-if="keyId"
              >with deployment key
              <code class="font-mono text-foreground">{{
                keyId
              }}</code></template
            ><template v-else>(this deployment has no key yet)</template>
            over the JCS bytes of the document. A published version cannot be
            edited or deleted; a change is a new version.
          </p>
        </div>
      </Alert>
    </div>

    <div class="flex flex-wrap justify-end gap-2 border-t border-border p-4">
      <Button
        variant="outline"
        type="button"
        data-testid="back-to-editor"
        :disabled="publishing"
        @click="$emit('back')"
        >Back to the editor</Button
      >
      <Button
        type="button"
        data-testid="publish"
        :disabled="publishing"
        @click="$emit('publish')"
        ><ShieldCheck /> Publish version {{ version }}</Button
      >
    </div>
  </div>
</template>
