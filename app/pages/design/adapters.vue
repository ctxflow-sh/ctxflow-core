<script setup lang="ts">
/** Mockup (R4 H1): adapters of an environment: list, draft editor, review and publish, history, states, worker setup. */
import {
  ArrowUpRight,
  CircleAlert,
  FilePenLine,
  KeyRound,
  LockKeyhole,
  Plus,
  ShieldCheck,
  Unplug,
} from "@lucide/vue";
import DesignNotes from "@/components/design/DesignNotes.vue";
import KitSection from "@/components/app/KitSection.vue";
import CodeBlock from "@/components/views/CodeBlock.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  ADAPTERS,
  DIGEST,
  DOC_INDEX_BROKEN,
  DOC_INDEX_V1,
  DOC_INDEX_V2,
  ENV_NAME,
  KEY_ID,
  SCHEMA_ID,
  VALIDATION_ERRORS,
  VERSIONS,
  diffLines,
  parseErrors,
  pretty,
} from "@/design/adapters";
import { formatDateTime } from "@/lib/format";

useHead({ title: "Adapters · design · ctxflow" });

const NAV = [
  { id: "list", label: "List" },
  { id: "editor", label: "Draft editor" },
  { id: "review", label: "Review and publish" },
  { id: "history", label: "Versions" },
  { id: "states", label: "States" },
  { id: "worker", label: "Worker setup" },
] as const;

const text = ref(pretty(DOC_INDEX_BROKEN));
const lines = computed(() => text.value.split("\n"));
const errors = computed(() => parseErrors(VALIDATION_ERRORS, text.value));
const errorLines = computed(
  () => new Set(errors.value.flatMap((e) => (e.line === null ? [] : [e.line]))),
);

const diff = diffLines(pretty(DOC_INDEX_V1), pretty(DOC_INDEX_V2));
const added = diff.filter((d) => d.kind === "add").length;
const removed = diff.filter((d) => d.kind === "del").length;
const draft = ADAPTERS[0]?.draft ?? null;
const current = ADAPTERS[0]?.published ?? null;

const WORKER_ENV = `CTXFLOW_WORKER_OBSERVE_ADAPTERS=control
CTXFLOW_ADAPTER_PUBLIC_KEY="<paste the PEM of the deployment public key>"
# one per connection named in the adapters (kb_db, kb_bucket):
CTXFLOW_WORKER_OBSERVE_SOURCE_KB_BUCKET=s3-bucket-name`;
const VIEW_CMD = "observe index --print-view";
const PUBKEY_CMD = "openssl pkey -in adapter-signing.pem -pubout";

const DOT: Record<"add" | "del" | "same", string> = {
  add: "bg-success/10 text-foreground",
  del: "bg-destructive/10 text-foreground line-through decoration-destructive/40",
  same: "text-muted-foreground",
};
const SIGN: Record<"add" | "del" | "same", string> = {
  add: "+",
  del: "-",
  same: " ",
};
</script>

<template>
  <div class="mx-auto max-w-6xl pb-16">
    <NuxtLink
      to="/design"
      class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
      data-testid="back-to-design"
    >
      Design mockups
    </NuxtLink>
    <ViewHeader
      eyebrow="R4 · H1 · design"
      title="Adapters"
      :description="`Observer adapters of the ${ENV_NAME} environment: declarative documents that the worker verifies and applies. Create, review, sign and publish them here, not only through the session API.`"
    >
      <Button type="button" data-testid="new-adapter"
        ><Plus /> New adapter</Button
      >
    </ViewHeader>

    <DesignNotes title="Design notes · what exists and what this page proposes">
      <h3>Already in the API (no change needed)</h3>
      <ul>
        <li>
          <code>GET .../adapters</code> gives each adapter with its open
          <code>draft</code> and latest <code>published</code> version: the list
          needs nothing else. "Has draft" is <code>draft !== null</code>.
        </li>
        <li>
          <code>POST</code> create, <code>PUT .../draft</code> save,
          <code>POST .../publish</code> with <code>{ draftId, digest }</code>,
          <code>GET .../versions</code>. The review step publishes exactly the
          <code>digest</code> it shows, so a draft that changed in between
          answers 409.
        </li>
        <li>
          The diff needs no endpoint: both documents are in the list and the
          versions response. The page diffs the pretty-printed JSON by line.
        </li>
        <li>
          Permission <code>adapter</code>: owner and admin. Others see the
          denied state (the page is hidden in the navigation for them).
        </li>
        <li>
          The 422 body is <code>data.errors: string[]</code>, each
          <code>&lt;json pointer&gt; &lt;message&gt;</code>. The mockup splits
          at the first space and finds the line by its path.
        </li>
      </ul>
      <h3>Gaps found (proposed additions)</h3>
      <ul>
        <li>
          <strong>The public key is not exposed by core today.</strong> Only
          <code>keyId</code> is (in each version and in
          <code>GET /v1/adapters</code>). The operator derives the PEM by hand
          with <code>openssl pkey -pubout</code> from the private key. Proposed:
          <code>GET /api/adapters/signing-key</code> returning
          <code>{ algorithm: "Ed25519", keyId, publicKeyPem } | null</code>
          (permission <code>adapter:read</code>; null = no key configured). Both
          the Worker setup panel and the no-key warning use it.
        </li>
        <li>
          The 503 "no signing key" only shows when publishing. With the same
          endpoint the page warns before the operator reviews anything.
        </li>
        <li>
          Drafts are not validated on save; the 422 appears at publish.
          Optional:
          <code>POST .../adapters/:id/validate</code> (same checks, no signing)
          so "Validate" can run while editing.
        </li>
      </ul>
    </DesignNotes>

    <nav class="mb-2 flex flex-wrap gap-1.5" data-testid="adapters-nav">
      <a
        v-for="n in NAV"
        :key="n.id"
        :href="`#${n.id}`"
        class="rounded-md border border-border px-2.5 py-1 font-mono text-xs text-muted-foreground transition-colors hover:border-primary/50 hover:text-foreground"
        >{{ n.label }}</a
      >
    </nav>

    <KitSection title="1 · Adapters of the environment">
      <div id="list" class="overflow-hidden rounded-lg border border-border">
        <Table data-testid="adapter-list">
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Kind</TableHead>
              <TableHead>Latest published</TableHead>
              <TableHead>Published at</TableHead>
              <TableHead>Draft</TableHead>
              <TableHead class="text-right">
                <span class="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow
              v-for="a in ADAPTERS"
              :key="a.id"
              data-testid="adapter-row"
              :data-adapter="a.name"
            >
              <TableCell class="font-mono text-[13px]">{{ a.name }}</TableCell>
              <TableCell>
                <Badge variant="outline" data-testid="adapter-kind">{{
                  a.kind
                }}</Badge>
              </TableCell>
              <TableCell class="font-mono text-xs">
                <span
                  v-if="a.published"
                  class="text-foreground"
                  data-testid="adapter-config-version"
                  >{{ a.published.configVersion }}</span
                >
                <span
                  v-else
                  class="text-muted-foreground"
                  data-testid="adapter-unpublished"
                  >never published (the worker does not receive it)</span
                >
              </TableCell>
              <TableCell class="text-[13px] text-muted-foreground tabular-nums">
                {{
                  a.published?.publishedAt
                    ? `${formatDateTime(a.published.publishedAt)} UTC`
                    : "-"
                }}
              </TableCell>
              <TableCell>
                <Badge
                  v-if="a.draft"
                  variant="soft"
                  data-testid="adapter-has-draft"
                  ><FilePenLine /> draft
                  <span class="font-mono">{{
                    a.draft.digest?.slice(0, 8)
                  }}</span></Badge
                >
                <span v-else class="text-xs text-muted-foreground">none</span>
              </TableCell>
              <TableCell class="text-right">
                <Button variant="ghost" size="sm" type="button">{{
                  a.draft ? "Edit draft" : "New draft"
                }}</Button>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
      <p class="mt-2 max-w-3xl text-xs text-muted-foreground">
        The worker applies the latest published version of each adapter, never
        the draft. A row with no published version is shown as such, so nobody
        believes the worker already observes it.
      </p>
    </KitSection>

    <KitSection title="2 · Draft editor · 422 errors per path">
      <div id="editor" data-testid="adapter-editor">
        <div class="mb-3 flex flex-wrap items-center gap-2 text-sm">
          <code class="font-mono font-medium">kb-pgvector</code>
          <Badge variant="outline">index</Badge>
          <Badge variant="soft"
            >draft <span class="font-mono">av_104</span></Badge
          >
          <span class="text-xs text-muted-foreground"
            >Name and kind are fixed after creation. Saving does not validate;
            publishing does.</span
          >
        </div>
        <div class="grid gap-6 lg:grid-cols-[minmax(0,1fr)_22rem]">
          <div
            class="grid grid-cols-[auto_minmax(0,1fr)] overflow-hidden rounded-lg border border-border bg-card"
          >
            <div
              class="select-none border-r border-border bg-muted/40 py-2 pr-2 pl-3 text-right font-mono text-xs leading-5 text-muted-foreground"
              aria-hidden="true"
              data-testid="editor-gutter"
            >
              <div
                v-for="(_, i) in lines"
                :key="i"
                :class="
                  errorLines.has(i + 1)
                    ? 'font-semibold text-destructive'
                    : undefined
                "
              >
                {{ i + 1 }}
              </div>
            </div>
            <div class="relative">
              <div
                class="pointer-events-none absolute inset-x-0 top-2"
                aria-hidden="true"
              >
                <div
                  v-for="(_, i) in lines"
                  :key="i"
                  :class="[
                    'h-5',
                    errorLines.has(i + 1) ? 'bg-destructive/10' : '',
                  ]"
                />
              </div>
              <Textarea
                :model-value="text"
                class="relative min-h-[26rem] resize-none rounded-none border-0 bg-transparent font-mono text-xs leading-5 whitespace-pre shadow-none md:text-xs"
                spellcheck="false"
                aria-label="Adapter document (JSON)"
                data-testid="editor-textarea"
                aria-invalid="true"
                @update:model-value="(v: string | number) => (text = String(v))"
              />
            </div>
          </div>

          <aside data-testid="editor-errors">
            <div
              class="rounded-lg border border-destructive/40 bg-destructive/5 p-4"
            >
              <p
                class="flex items-center gap-2 text-sm font-medium text-destructive"
              >
                <CircleAlert class="size-4" aria-hidden="true" />
                Publish refused: {{ errors.length }} errors (422)
              </p>
              <p class="mt-1 text-xs text-muted-foreground">
                Nothing was signed. The draft is saved as you typed it.
              </p>
              <ul class="mt-3 flex flex-col gap-3">
                <li
                  v-for="e in errors"
                  :key="e.path + e.message"
                  data-testid="editor-error"
                  :data-path="e.path"
                  class="text-[13px]"
                >
                  <div class="flex items-center gap-2">
                    <code class="font-mono text-xs break-all">{{
                      e.path
                    }}</code>
                    <Badge
                      v-if="e.line !== null"
                      variant="outline"
                      class="px-1.5 py-0 font-mono text-[10px]"
                      >line {{ e.line }}</Badge
                    >
                  </div>
                  <p class="mt-0.5 text-muted-foreground">{{ e.message }}</p>
                </li>
              </ul>
            </div>
            <p class="mt-3 text-xs text-muted-foreground">
              A regular expression is checked with JS
              <code class="font-mono">RegExp</code> only as a pre-check. The
              edge stays the authority at run time, so
              <code class="font-mono">(?P&lt;n&gt;...)</code> is refused here
              too.
            </p>
          </aside>
        </div>
        <div class="mt-4 flex flex-wrap gap-2">
          <Button variant="outline" type="button" data-testid="save-draft"
            >Save draft</Button
          >
          <Button type="button" data-testid="go-review"
            >Review and publish</Button
          >
        </div>
      </div>
    </KitSection>

    <KitSection title="3 · Review and publish">
      <div
        id="review"
        class="rounded-lg border border-border bg-card"
        data-testid="adapter-review"
      >
        <div
          class="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-border p-4"
        >
          <div>
            <p class="text-sm font-medium">
              Publish <code class="font-mono">kb-pgvector</code> version 2
            </p>
            <p class="mt-0.5 text-xs text-muted-foreground">
              You publish exactly this content. If the draft changes before you
              confirm, the publish is refused.
            </p>
          </div>
          <dl
            class="ml-auto grid grid-cols-[auto_auto] gap-x-3 gap-y-0.5 text-xs"
          >
            <dt class="text-muted-foreground">Draft</dt>
            <dd class="font-mono" data-testid="review-draft-id">
              {{ draft?.id }}
            </dd>
            <dt class="text-muted-foreground">Digest</dt>
            <dd class="font-mono" data-testid="review-digest">
              {{ draft?.digest }}
            </dd>
            <dt class="text-muted-foreground">Will be</dt>
            <dd class="font-mono">kb-pgvector@2+{{ DIGEST.indexV2 }}</dd>
          </dl>
        </div>

        <div class="p-4">
          <div class="mb-2 flex flex-wrap items-center gap-2 text-sm">
            <span class="font-medium">Changes against</span>
            <code class="font-mono text-xs">{{ current?.configVersion }}</code>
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
          <Alert status="info" data-testid="review-view-note">
            <div data-slot="alert-description" class="text-[13px]">
              <p class="font-medium">
                This is an index adapter: one step is yours
              </p>
              <p class="mt-1 text-muted-foreground">
                The worker reads the view
                <code class="font-mono text-foreground">ctxflow_kb_chunks</code
                >, and it must exist before the worker applies version 2. The
                customer reviews and creates it in their own database. Generate
                the SQL with:
              </p>
              <CodeBlock
                :code="VIEW_CMD"
                testid="review-print-view"
                class="mt-2 rounded-md"
              />
              <p class="mt-2 text-xs text-muted-foreground">
                At level N2 the view also exposes
                <code class="font-mono">text_hash</code>. Source adapters need
                no view: this note does not show for them.
              </p>
            </div>
          </Alert>
          <Alert status="success" data-testid="review-signing-note">
            <div data-slot="alert-description" class="text-[13px]">
              <p class="font-medium">Signed and frozen</p>
              <p class="mt-1 text-muted-foreground">
                Ed25519 with deployment key
                <code class="font-mono text-foreground">{{ KEY_ID }}</code>
                over the JCS bytes of the document. A published version cannot
                be edited or deleted; a change is a new version.
              </p>
            </div>
          </Alert>
        </div>

        <div
          class="flex flex-wrap justify-end gap-2 border-t border-border p-4"
        >
          <Button variant="outline" type="button">Back to the editor</Button>
          <Button type="button" data-testid="publish"
            ><ShieldCheck /> Publish version 2</Button
          >
        </div>
      </div>
    </KitSection>

    <KitSection title="4 · Version history">
      <div id="history" class="overflow-hidden rounded-lg border border-border">
        <Table data-testid="adapter-versions">
          <TableHeader>
            <TableRow>
              <TableHead>Version</TableHead>
              <TableHead>Status</TableHead>
              <TableHead>Published at</TableHead>
              <TableHead>Digest</TableHead>
              <TableHead>Key</TableHead>
              <TableHead>Schema</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow
              v-for="v in VERSIONS"
              :key="v.id"
              data-testid="version-row"
              :data-status="v.status"
            >
              <TableCell class="font-mono text-xs">{{
                v.configVersion ??
                `${String(v.document.name)}@${String(v.document.version)} (draft)`
              }}</TableCell>
              <TableCell>
                <Badge :variant="v.status === 'draft' ? 'soft' : 'outline'">{{
                  v.status === "draft"
                    ? "draft"
                    : v.id === current?.id
                      ? "latest"
                      : "published"
                }}</Badge>
              </TableCell>
              <TableCell
                class="text-[13px] text-muted-foreground tabular-nums"
                >{{
                  v.publishedAt ? `${formatDateTime(v.publishedAt)} UTC` : "-"
                }}</TableCell
              >
              <TableCell class="font-mono text-xs">{{ v.digest }}</TableCell>
              <TableCell class="font-mono text-xs text-muted-foreground">{{
                v.keyId ?? "-"
              }}</TableCell>
              <TableCell class="font-mono text-[11px] text-muted-foreground">{{
                v.schemaId === SCHEMA_ID ? "adapter 0.1.0" : (v.schemaId ?? "-")
              }}</TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
      <p class="mt-2 max-w-3xl text-xs text-muted-foreground">
        Newest first, the open draft on top. A row opens read-only with its
        document and a diff against the previous version. There is no rollback:
        to go back, copy an old document into a new draft and publish it as a
        new version.
      </p>
    </KitSection>

    <KitSection title="5 · States">
      <div
        id="states"
        class="grid gap-4 md:grid-cols-2"
        data-testid="adapter-states"
      >
        <Alert status="warning" data-testid="state-no-key">
          <div data-slot="alert-description" class="text-[13px]">
            <p class="flex items-center gap-1.5 font-medium">
              <KeyRound class="size-3.5" aria-hidden="true" /> This deployment
              cannot sign adapters (503)
            </p>
            <p class="mt-1 text-muted-foreground">
              The publish was refused because the control plane has no signing
              key. Your draft is safe. Ask the operator of this deployment to
              set
              <code class="font-mono text-foreground"
                >CTXFLOW_ADAPTER_SIGNING_KEY</code
              >
              (a PKCS#8 PEM, or the base64 of the 32-byte seed) and restart,
              then publish again. Reading and saving drafts keep working.
            </p>
            <p class="mt-1 text-xs text-muted-foreground">
              The same 503 shows, with its own text, when the adapter schema
              cannot be used: "Adapter schema is not usable".
            </p>
          </div>
        </Alert>
        <Alert status="destructive" data-testid="state-denied">
          <div data-slot="alert-description" class="text-[13px]">
            <p class="flex items-center gap-1.5 font-medium">
              <LockKeyhole class="size-3.5" aria-hidden="true" /> Only owners
              and admins manage adapters
            </p>
            <p class="mt-1 text-muted-foreground">
              Your role in this organization is
              <strong class="text-foreground">member</strong>. Ask an owner or
              admin to publish. You can still see which version the worker
              receives; the documents are hidden.
            </p>
          </div>
        </Alert>
        <Alert status="warning" data-testid="state-conflict">
          <div data-slot="alert-description" class="text-[13px]">
            <p class="flex items-center gap-1.5 font-medium">
              <CircleAlert class="size-3.5" aria-hidden="true" /> The draft
              changed while you were reviewing (409)
            </p>
            <p class="mt-1 text-muted-foreground">
              Someone saved a new draft, so the digest you reviewed is not the
              open one. Nothing was published. Reload the review to see the new
              changes. The same 409 shows when this exact version is already
              published.
            </p>
          </div>
        </Alert>
        <div
          class="flex flex-col items-start gap-3 rounded-lg border border-dashed border-border p-5"
          data-testid="state-empty"
        >
          <span class="grid size-9 place-items-center rounded-full bg-accent">
            <Unplug class="size-4 text-accent-foreground" aria-hidden="true" />
          </span>
          <div>
            <p class="text-sm font-medium">
              No adapters in this environment yet
            </p>
            <p class="mt-1 max-w-md text-[13px] text-muted-foreground">
              An adapter tells an observer how to read an index or a source of
              documents, so ctxflow can tell if the context an agent used was
              still current. Without one, the lineage views show "unknown".
            </p>
          </div>
          <div class="flex flex-wrap gap-2">
            <Button size="sm" type="button"><Plus /> New adapter</Button>
            <Button variant="outline" size="sm" as-child>
              <NuxtLink
                to="/docs/edge-quickstart#observers"
                data-testid="empty-docs-link"
                >Read about observers <ArrowUpRight
              /></NuxtLink>
            </Button>
          </div>
        </div>
      </div>
    </KitSection>

    <KitSection title="6 · Worker setup · where the worker gets them">
      <div
        id="worker"
        class="grid gap-6 lg:grid-cols-2"
        data-testid="worker-setup"
      >
        <div>
          <h2 class="mb-1 text-sm font-medium">
            Environment of the edge worker
          </h2>
          <p class="mb-3 text-[13px] text-muted-foreground">
            With <code class="font-mono">control</code>, the worker downloads
            the latest published adapters with the environment API key (<code
              class="font-mono"
              >GET /v1/adapters</code
            >), verifies each signature with the pinned public key, and applies
            only the signed document.
          </p>
          <CodeBlock
            :code="WORKER_ENV"
            testid="worker-env"
            class="rounded-lg"
          />
        </div>
        <div>
          <h2 class="mb-1 text-sm font-medium">Deployment signing key</h2>
          <dl
            class="mb-3 grid grid-cols-[7rem_minmax(0,1fr)] gap-x-4 gap-y-2 rounded-lg border border-border bg-card p-4 text-[13px]"
          >
            <dt class="text-muted-foreground">Algorithm</dt>
            <dd class="font-mono">Ed25519</dd>
            <dt class="text-muted-foreground">keyId</dt>
            <dd class="font-mono" data-testid="worker-key-id">{{ KEY_ID }}</dd>
            <dt class="text-muted-foreground">Public key</dt>
            <dd data-testid="worker-public-key">
              <div
                class="rounded-md border border-dashed border-warning/50 bg-warning/5 p-3 font-mono text-[11px] leading-snug text-muted-foreground"
              >
                -----BEGIN PUBLIC KEY-----<br />
                MCowBQYDK2VwAyEA ... placeholder ...<br />
                -----END PUBLIC KEY-----
              </div>
              <p class="mt-2 text-xs text-muted-foreground">
                Placeholder: core does not expose the public key yet (see the
                notes above). Until it does, derive it where the private key
                lives:
              </p>
              <CodeBlock
                :code="PUBKEY_CMD"
                testid="worker-pubkey-cmd"
                class="mt-2 rounded-md"
              />
            </dd>
          </dl>
          <p class="text-xs text-muted-foreground">
            Rotating the key means a new private key, publishing the adapters
            again and updating the pin. A worker that pins the new key does not
            apply versions signed with the old one: the page shows the
            <code class="font-mono">keyId</code> of each version so the mismatch
            is visible.
          </p>
        </div>
      </div>
    </KitSection>
  </div>
</template>
