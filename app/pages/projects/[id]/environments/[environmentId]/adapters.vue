<script setup lang="ts">
/** Adapters of the environment: list, draft editor, review and publish, versions and worker setup. */
import { Plus } from "@lucide/vue";
import { toast } from "vue-sonner";
import type {
  AdapterDocument,
  AdapterSummary,
  AdapterVersion,
  SigningKeyResponse,
  ValidateAdapterResponse,
} from "#shared/adapters";
import AdapterEditor from "@/components/views/AdapterEditor.vue";
import AdapterEmpty from "@/components/views/AdapterEmpty.vue";
import AdapterList from "@/components/views/AdapterList.vue";
import AdapterReview from "@/components/views/AdapterReview.vue";
import AdapterStateAlert from "@/components/views/AdapterStateAlert.vue";
import AdapterVersions from "@/components/views/AdapterVersions.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import WorkerSetup from "@/components/views/WorkerSetup.vue";
import KitSection from "@/components/app/KitSection.vue";
import { Button } from "@/components/ui/button";
import {
  parseDocument,
  parseErrors,
  pretty,
  unavailableReason,
  validationErrors,
  type PathError,
} from "@/lib/adapters";
import { errorMessage, errorStatus, isNotFound } from "@/lib/errors";
import { environmentPath } from "@/lib/nav";

const route = useRoute();
const projectId = String(route.params.id);
const environmentId = String(route.params.environmentId);
const pid = encodeURIComponent(projectId);
const eid = encodeURIComponent(environmentId);
const base = `/api/projects/${pid}/environments/${eid}/adapters`;
const { can, role } = useOrgRole();

const { data: environments, error: environmentsError } = await useFetch(
  `/api/projects/${pid}/environments`,
);
const environment = environmentsError.value
  ? undefined
  : environments.value?.find((e) => e.id === environmentId);
if (environment === undefined) {
  const failure = environmentsError.value;
  throw createError({
    statusCode:
      failure && !isNotFound(failure) ? (errorStatus(failure) ?? 502) : 404,
    statusMessage:
      failure && !isNotFound(failure)
        ? "Could not load the environment"
        : "Environment not found",
    fatal: true,
  });
}
useActiveEnvironment().set({ projectId, environmentId });
useHead({ title: () => `Adapters · ${environment.name} · ctxflow` });

const {
  data: adapters,
  error: listError,
  refresh: refreshList,
} = await useFetch<AdapterSummary[]>(base);
const { data: signingKeyResponse } = await useFetch<SigningKeyResponse>(
  "/api/adapters/signing-key",
);
/** Public signing key of the deployment; null when it has no usable key (or the request failed). */
const signingKey = computed(() => signingKeyResponse.value?.signingKey ?? null);
/** The key is known to be missing: the request worked and said so. */
const noKey = computed(() => signingKeyResponse.value?.signingKey === null);

/** Owner or admin: the server refuses everyone else, this hides what it would refuse. */
const canManage = computed(() => can({ adapter: ["update"] }));
const denied = computed(() => errorStatus(listError.value) === 403);

/** What the work area shows: nothing, the editor of a draft, or the review of the saved draft. */
const mode = ref<"none" | "editor" | "review">("none");
/** Adapter whose versions and draft are on screen; null while a new adapter is being typed. */
const selectedId = ref<string | null>(null);
const creating = ref(false);
const text = ref("");
const dirty = ref(false);
const busy = ref(false);
const errors = ref<PathError[]>([]);
const errorTitle = ref("");
const validVersion = ref<string | null>(null);
const draft = ref<AdapterVersion | null>(null);
const versions = ref<AdapterVersion[]>([]);
const notice = ref<"conflict" | "schema" | "no-key" | null>(null);

const selected = computed(
  () => adapters.value?.find((a) => a.id === selectedId.value) ?? null,
);
const editorAdapter = computed(() =>
  selected.value
    ? {
        name: selected.value.name,
        kind: selected.value.kind,
        draftId: draft.value?.id ?? null,
      }
    : null,
);
/** Connections the adapters name, to list their variables in the worker setup. */
const connections = computed(() => {
  const seen = new Map<string, { name: string; kind: string }>();
  for (const a of adapters.value ?? []) {
    const doc = a.published?.document ?? a.draft?.document;
    const name = doc?.connection;
    if (typeof name === "string")
      seen.set(`${a.kind}/${name}`, { name, kind: a.kind });
  }
  return [...seen.values()];
});

const STARTER = {
  kind: "source",
  name: "my-docs",
  version: "1",
  connection: "docs",
  backend: "dir",
  level: "N1",
};

function resetChecks(): void {
  errors.value = [];
  validVersion.value = null;
  notice.value = null;
}

/** Counts editor openings: a response of an earlier one must not touch the current one. */
let session = 0;

/** What a request depended on when it started: editor session, selected adapter and editor text. */
interface Stamp {
  session: number;
  adapterId: string | null;
  text: string;
}

function stamp(): Stamp {
  return {
    session,
    adapterId: selectedId.value,
    text: text.value,
  };
}

/**
 * The one guard of every async call of this page: true while the request still describes what is
 * on screen (same session and adapter, and with `sameText` the same editor text). Responses are
 * applied only when it holds.
 */
function fresh(at: Stamp, sameText = false): boolean {
  return (
    at.session === session &&
    at.adapterId === selectedId.value &&
    (!sameText || at.text === text.value)
  );
}

async function loadVersions(id: string): Promise<void> {
  const at = stamp();
  try {
    const loaded = await $fetch<AdapterVersion[]>(`${base}/${id}/versions`);
    if (fresh(at) && selectedId.value === id) versions.value = loaded;
  } catch (e) {
    if (!fresh(at)) return;
    versions.value = [];
    toast.error(errorMessage(e, "Could not load the versions."));
  }
}

function startNew(): void {
  session++;
  selectedId.value = null;
  creating.value = true;
  versions.value = [];
  draft.value = null;
  text.value = pretty(STARTER);
  dirty.value = true;
  resetChecks();
  mode.value = "editor";
}

async function showVersions(id: string): Promise<void> {
  session++;
  selectedId.value = id;
  versions.value = [];
  creating.value = false;
  mode.value = "none";
  await loadVersions(id);
}

async function startEdit(id: string): Promise<void> {
  session++;
  const a = adapters.value?.find((x) => x.id === id);
  if (a === undefined) return;
  selectedId.value = id;
  versions.value = [];
  creating.value = false;
  draft.value = a.draft;
  const doc = a.draft?.document ?? a.published?.document ?? STARTER;
  text.value = pretty(doc);
  dirty.value = false;
  resetChecks();
  mode.value = "editor";
  await loadVersions(id);
}

/** Shows the errors of a refused request, or a toast when it carries none. */
function showFailure(e: unknown, title: string, fallback: string): void {
  const list = validationErrors(e);
  if (errorStatus(e) === 422 && list.length > 0) {
    errors.value = parseErrors(list, text.value);
    errorTitle.value = title;
  } else {
    toast.error(errorMessage(e, fallback));
  }
}

/** The editor text as a document; on failure shows why in the error panel and returns null. */
function documentOfText(): AdapterDocument | null {
  const parsed = parseDocument(text.value);
  if (parsed.document !== null) return parsed.document;
  errors.value = [{ path: "/", message: parsed.error, line: null }];
  errorTitle.value = "Not a valid document";
  return null;
}

/** Saves the text as the draft (creates the adapter first time). False when it was not saved. */
async function save(): Promise<boolean> {
  const document = documentOfText();
  if (document === null) return false;
  const at = stamp();
  busy.value = true;
  try {
    const saved = creating.value
      ? await $fetch<AdapterVersion>(base, {
          method: "POST",
          body: { document },
        })
      : await $fetch<AdapterVersion>(
          `${base}/${selectedId.value ?? ""}/draft`,
          { method: "PUT", body: { document } },
        );
    if (!fresh(at)) {
      await refreshList(); // the editor moved on: only the list learns of the save
      return false;
    }
    draft.value = saved;
    // Keystrokes typed while the request was pending are not saved: keep them dirty.
    dirty.value = text.value !== at.text;
    validVersion.value = null;
    errors.value = [];
    if (creating.value) {
      creating.value = false;
      selectedId.value = saved.adapterId;
    }
    await refreshList();
    if (selectedId.value) await loadVersions(selectedId.value);
    toast.success("Draft saved.");
    return true;
  } catch (e) {
    if (fresh(at, true)) {
      showFailure(e, "Draft refused (422)", "Could not save the draft.");
    }
    return false;
  } finally {
    busy.value = false;
  }
}

/** Checks the text with the server (the checks of a publish, no signing). True when it is valid. */
async function validate(): Promise<boolean> {
  const document = documentOfText();
  if (document === null) return false;
  if (selectedId.value === null) return false;
  const at = stamp();
  busy.value = true;
  try {
    const ok = await $fetch<ValidateAdapterResponse>(
      `${base}/${selectedId.value}/validate`,
      { method: "POST", body: { document } },
    );
    // A result for text that is no longer in the editor says nothing about it.
    if (!fresh(at, true)) return false;
    errors.value = [];
    validVersion.value = ok.configVersion;
    return true;
  } catch (e) {
    if (!fresh(at, true)) return false;
    validVersion.value = null;
    showSchemaOrFailure(e, "Validation failed (422)", "Could not validate.");
    return false;
  } finally {
    busy.value = false;
  }
}

/** A 503 of the schema gets its own notice; anything else is a refusal of the document. */
function showSchemaOrFailure(
  e: unknown,
  title: string,
  fallback: string,
): void {
  if (errorStatus(e) === 503) notice.value = "schema";
  else showFailure(e, title, fallback);
}

async function review(): Promise<void> {
  resetChecks();
  if ((dirty.value || draft.value === null) && !(await save())) return;
  if (dirty.value) return; // typed while saving: the review would show an older text
  if ((await validate()) && !dirty.value) mode.value = "review";
}

async function publish(): Promise<void> {
  const open = draft.value;
  if (open === null || open.digest === null || selectedId.value === null)
    return;
  const at = stamp();
  busy.value = true;
  notice.value = null;
  try {
    const published = await $fetch<AdapterVersion>(
      `${base}/${selectedId.value}/publish`,
      { method: "POST", body: { draftId: open.id, digest: open.digest } },
    );
    toast.success(`Published ${published.configVersion ?? ""}.`);
    await refreshList();
    if (!fresh(at)) return;
    mode.value = "none";
    draft.value = null;
    await loadVersions(at.adapterId ?? "");
  } catch (e) {
    const status = errorStatus(e);
    if (!fresh(at)) {
      toast.error(errorMessage(e, "Could not publish."));
      return;
    }
    if (status === 409) notice.value = "conflict";
    else if (status === 503) {
      notice.value = unavailableReason(e) === "schema" ? "schema" : "no-key";
    } else if (status === 422) {
      mode.value = "editor";
      showFailure(e, "Publish refused (422)", "Could not publish.");
    } else toast.error(errorMessage(e, "Could not publish."));
  } finally {
    busy.value = false;
  }
}

/** After a 409: reloads the list and the open draft into the editor. */
async function reloadDraft(): Promise<void> {
  await refreshList();
  if (selectedId.value) await startEdit(selectedId.value);
}

function onInput(value: string): void {
  text.value = value;
  dirty.value = true;
  validVersion.value = null;
}
</script>

<template>
  <div class="mx-auto max-w-6xl pb-16">
    <NuxtLink
      :to="environmentPath(projectId, environmentId)"
      class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
    >
      {{ environment.name }}
    </NuxtLink>
    <ViewHeader
      :eyebrow="`Observe · ${environment.name}`"
      title="Adapters"
      :description="`Observer adapters of the ${environment.name} environment: declarative documents that the worker verifies and applies. Create, review, sign and publish them here, not only through the session API.`"
    >
      <Button
        v-if="canManage && !denied"
        type="button"
        data-testid="new-adapter"
        :disabled="busy"
        @click="startNew"
        ><Plus /> New adapter</Button
      >
    </ViewHeader>

    <AdapterStateAlert
      v-if="denied"
      kind="denied"
      :role="role ?? undefined"
      class="mb-6"
    />
    <ViewError
      v-else-if="listError"
      what="the adapters"
      @retry="refreshList()"
    />
    <template v-else-if="adapters">
      <div class="mb-6 flex flex-col gap-3">
        <AdapterStateAlert v-if="canManage && noKey" kind="no-key" />
        <AdapterStateAlert
          v-if="!canManage"
          kind="denied"
          :role="role ?? undefined"
        />
      </div>

      <KitSection title="Adapters of the environment">
        <AdapterList
          v-if="adapters.length > 0"
          :adapters="adapters"
          :can-manage="canManage"
          :selected-id="selectedId"
          :busy="busy"
          @edit="startEdit"
          @versions="showVersions"
        />
        <AdapterEmpty
          v-else-if="!creating"
          :can-manage="canManage"
          :busy="busy"
          @create="startNew"
        />
      </KitSection>

      <KitSection v-if="mode === 'editor' && canManage" title="Draft editor">
        <AdapterEditor
          :model-value="text"
          :adapter="editorAdapter"
          :errors="errors"
          :error-title="errorTitle"
          :valid-version="validVersion"
          :busy="busy"
          @update:model-value="onInput"
          @save="save"
          @validate="validate"
          @review="review"
        />
        <AdapterStateAlert
          v-if="notice === 'schema'"
          kind="schema"
          class="mt-4"
        />
      </KitSection>

      <KitSection
        v-if="mode === 'review' && canManage && draft"
        title="Review and publish"
      >
        <div class="flex flex-col gap-4">
          <AdapterStateAlert v-if="notice === 'no-key'" kind="no-key" />
          <AdapterStateAlert v-else-if="notice === 'schema'" kind="schema" />
          <AdapterStateAlert v-else-if="notice === 'conflict'" kind="conflict">
            <Button
              variant="outline"
              size="sm"
              type="button"
              class="mt-2"
              data-testid="reload-draft"
              @click="reloadDraft"
              >Reload the draft</Button
            >
          </AdapterStateAlert>
          <AdapterReview
            :draft="draft"
            :current="selected?.published ?? null"
            :key-id="signingKey?.keyId ?? null"
            :publishing="busy"
            @back="mode = 'editor'"
            @publish="publish"
          />
        </div>
      </KitSection>

      <KitSection
        v-if="selected && versions.length > 0"
        :title="`Versions of ${selected.name}`"
      >
        <AdapterVersions
          :versions="versions"
          :latest-id="selected.published?.id ?? null"
        />
      </KitSection>

      <KitSection title="Worker setup · where the worker gets them">
        <WorkerSetup :signing-key="signingKey" :connections="connections" />
      </KitSection>
    </template>
  </div>
</template>
