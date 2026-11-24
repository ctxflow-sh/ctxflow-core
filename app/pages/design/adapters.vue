<script setup lang="ts">
/** Mockup (R4 H1): the real adapters components fed with sample data. */
import DesignNotes from "@/components/design/DesignNotes.vue";
import KitSection from "@/components/app/KitSection.vue";
import AdapterEditor from "@/components/views/AdapterEditor.vue";
import AdapterEmpty from "@/components/views/AdapterEmpty.vue";
import AdapterList from "@/components/views/AdapterList.vue";
import AdapterReview from "@/components/views/AdapterReview.vue";
import AdapterStateAlert from "@/components/views/AdapterStateAlert.vue";
import AdapterVersions from "@/components/views/AdapterVersions.vue";
import WorkerSetup from "@/components/views/WorkerSetup.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Button } from "@/components/ui/button";
import { Plus } from "@lucide/vue";
import {
  ADAPTERS,
  DOC_INDEX_BROKEN,
  ENV_NAME,
  KEY_ID,
  SIGNING_KEY,
  VALIDATION_ERRORS,
  VERSIONS,
} from "@/design/adapters";
import { parseErrors, pretty } from "@/lib/adapters";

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
const errors = computed(() => parseErrors(VALIDATION_ERRORS, text.value));
const draft = ADAPTERS[0]?.draft ?? null;
const current = ADAPTERS[0]?.published ?? null;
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
      <h3>Gaps found (built in R4 H1)</h3>
      <ul>
        <li>
          <strong>The public key is not exposed by core today.</strong> Only
          <code>keyId</code> is (in each version and in
          <code>GET /v1/adapters</code>). The operator derives the PEM by hand
          with <code>openssl pkey -pubout</code> from the private key. Proposed:
          <code>GET /api/adapters/signing-key</code> returning
          <code>{ signingKey: { algorithm, keyId, publicKeyPem } | null }</code>
          (permission <code>adapter:read</code>; signingKey null = no key
          configured). Both the Worker setup panel and the no-key warning use
          it.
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
      <div id="list">
        <AdapterList :adapters="ADAPTERS" can-manage :selected-id="null" />
      </div>
    </KitSection>

    <KitSection title="2 · Draft editor · 422 errors per path">
      <div id="editor">
        <AdapterEditor
          v-model="text"
          :adapter="{ name: 'kb-pgvector', kind: 'index', draftId: 'av_104' }"
          :errors="errors"
          error-title="Validation failed (422)"
          :valid-version="null"
          :busy="false"
        />
      </div>
    </KitSection>

    <KitSection title="3 · Review and publish">
      <div id="review">
        <AdapterReview
          v-if="draft"
          :draft="draft"
          :current="current"
          :key-id="KEY_ID"
          :publishing="false"
        />
      </div>
    </KitSection>

    <KitSection title="4 · Version history">
      <div id="history">
        <AdapterVersions
          :versions="VERSIONS"
          :latest-id="current?.id ?? null"
        />
      </div>
    </KitSection>

    <KitSection title="5 · States">
      <div
        id="states"
        class="grid gap-4 md:grid-cols-2"
        data-testid="adapter-states"
      >
        <AdapterStateAlert kind="no-key" />
        <AdapterStateAlert kind="denied" role="member" />
        <AdapterStateAlert kind="conflict" />
        <AdapterEmpty can-manage />
      </div>
    </KitSection>

    <KitSection title="6 · Worker setup · where the worker gets them">
      <div id="worker">
        <WorkerSetup
          :signing-key="SIGNING_KEY"
          :connections="[
            { name: 'kb_db', kind: 'index' },
            { name: 'kb_bucket', kind: 'source' },
          ]"
        />
      </div>
    </KitSection>
  </div>
</template>
