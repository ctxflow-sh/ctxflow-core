<script setup lang="ts">
/** Where the worker gets the adapters: its environment and the public key of the deployment. */
import type { SigningKeyResponse } from "#shared/adapters";
import CodeBlock from "@/components/views/CodeBlock.vue";
import { rawPublicKeyBase64 } from "@/lib/adapters";

const props = defineProps<{
  /** Public signing key of the deployment; null when it has none. */
  signingKey: SigningKeyResponse["signingKey"];
  /** Connection names the adapters of the environment use (`kind` decides the variable). */
  connections: { name: string; kind: string }[];
}>();

/** `kb_db` as `KB_DB`: how the worker names the variable of a connection. */
function suffix(name: string): string {
  return name.toUpperCase().replace(/[^A-Z0-9]/g, "_");
}

const env = computed(() => {
  const raw = props.signingKey
    ? rawPublicKeyBase64(props.signingKey.publicKeyPem)
    : null;
  const lines = [
    "CTXFLOW_WORKER_OBSERVE_ADAPTERS=control",
    "CTXFLOW_CORE_ENDPOINT=<this core, e.g. https://core.example.com>",
    "CTXFLOW_API_KEY=<API key of this environment>",
    `CTXFLOW_ADAPTER_PUBLIC_KEY=${raw ?? "<no signing key on this deployment>"}`,
  ];
  if (props.connections.length > 0) {
    lines.push("# one per connection the adapters name:");
    for (const c of props.connections) {
      lines.push(
        c.kind === "source"
          ? `CTXFLOW_WORKER_OBSERVE_SOURCE_${suffix(c.name)}=<directory or S3 bucket name>`
          : `CTXFLOW_WORKER_OBSERVE_DSN_${suffix(c.name)}=<DSN of a read-only role on the view>`,
      );
    }
  }
  return lines.join("\n");
});
</script>

<template>
  <div class="grid gap-6 lg:grid-cols-2" data-testid="worker-setup">
    <div>
      <h2 class="mb-1 text-sm font-medium">Environment of the edge worker</h2>
      <p class="mb-3 text-[13px] text-muted-foreground">
        With <code class="font-mono">control</code>, the worker downloads the
        latest published adapters with the environment API key (<code
          class="font-mono"
          >GET /v1/adapters</code
        >), verifies each signature with the pinned public key, and applies only
        the signed document.
      </p>
      <CodeBlock :code="env" testid="worker-env" class="rounded-lg" />
    </div>
    <div>
      <h2 class="mb-1 text-sm font-medium">Deployment signing key</h2>
      <dl
        class="mb-3 grid grid-cols-[7rem_minmax(0,1fr)] gap-x-4 gap-y-2 rounded-lg border border-border bg-card p-4 text-[13px]"
      >
        <dt class="text-muted-foreground">Algorithm</dt>
        <dd class="font-mono">Ed25519</dd>
        <dt class="text-muted-foreground">keyId</dt>
        <dd class="font-mono" data-testid="worker-key-id">
          {{ signingKey?.keyId ?? "-" }}
        </dd>
        <dt class="text-muted-foreground">Public key</dt>
        <dd data-testid="worker-public-key-cell">
          <CodeBlock
            v-if="signingKey"
            :code="signingKey.publicKeyPem.trim()"
            testid="worker-public-key"
            class="rounded-md"
          />
          <p
            v-else
            class="text-xs text-muted-foreground"
            data-testid="worker-no-key"
          >
            This deployment has no signing key, so there is no public key to pin
            yet. See the notice at the top of the page.
          </p>
        </dd>
      </dl>
      <p class="text-xs text-muted-foreground">
        Rotating the key means a new private key, publishing the adapters again
        and updating the pin. A worker that pins the new key does not apply
        versions signed with the old one: the page shows the
        <code class="font-mono">keyId</code> of each version so the mismatch is
        visible.
      </p>
    </div>
  </div>
</template>
