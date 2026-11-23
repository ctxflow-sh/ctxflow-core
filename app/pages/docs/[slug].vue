<script setup lang="ts">
/** One customer guide, rendered on the server from `docs/*.md`. */
import { DOC_PAGES, type RenderedDoc } from "#shared/docs";

definePageMeta({ layout: "docs" });

const slug = String(useRoute().params.slug);
if (!DOC_PAGES.some((p) => p.slug === slug)) {
  throw createError({
    statusCode: 404,
    statusMessage: "Guide not found",
    fatal: true,
  });
}
const { data: doc, error } = await useFetch<RenderedDoc>(
  `/api/docs/${encodeURIComponent(slug)}`,
);
if (error.value || !doc.value) {
  throw createError({
    statusCode: error.value?.statusCode ?? 502,
    statusMessage: "Could not load the guide",
    fatal: true,
  });
}
useHead({ title: () => `${doc.value?.title ?? "Guide"} · ctxflow` });

const body = ref<HTMLElement | null>(null);
/** Adds a copy button to every code block (the HTML comes without scripts). */
onMounted(() => {
  for (const pre of body.value?.querySelectorAll("pre") ?? []) {
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = "Copy";
    button.className = "docs-copy";
    button.dataset.testid = "docs-copy";
    button.addEventListener("click", () => {
      const text = pre.querySelector("code")?.textContent ?? "";
      navigator.clipboard
        .writeText(text)
        .then(() => {
          button.textContent = "Copied";
          setTimeout(() => (button.textContent = "Copy"), 1500);
        })
        .catch(() => (button.textContent = "Select and copy"));
    });
    pre.append(button);
  }
});
</script>

<template>
  <article>
    <NuxtLink
      to="/docs"
      class="text-sm text-muted-foreground hover:underline"
      data-testid="docs-back"
      >Guides</NuxtLink
    >
    <!-- eslint-disable vue/no-v-html -- built from Markdown with raw HTML disabled (server/utils/markdown.ts) -->
    <div
      ref="body"
      class="docs-prose"
      :data-testid="`doc-${slug}`"
      v-html="doc?.html"
    />
    <!-- eslint-enable vue/no-v-html -->
  </article>
</template>

<style scoped>
.docs-prose :deep(h1) {
  margin: 0.5rem 0 1rem;
  font-size: 1.75rem;
  font-weight: 600;
  letter-spacing: -0.02em;
}
.docs-prose :deep(h2) {
  margin: 2.5rem 0 0.75rem;
  padding-top: 1.5rem;
  border-top: 1px solid var(--border);
  font-size: 1.3rem;
  font-weight: 600;
  letter-spacing: -0.01em;
}
.docs-prose :deep(h3) {
  margin: 1.75rem 0 0.5rem;
  font-size: 1.05rem;
  font-weight: 600;
}
.docs-prose :deep(p),
.docs-prose :deep(li) {
  line-height: 1.65;
  font-size: 0.925rem;
}
.docs-prose :deep(p),
.docs-prose :deep(ul),
.docs-prose :deep(ol),
.docs-prose :deep(table) {
  margin: 0.75rem 0;
}
.docs-prose :deep(ul) {
  list-style: disc;
  padding-left: 1.4rem;
}
.docs-prose :deep(ol) {
  list-style: decimal;
  padding-left: 1.4rem;
}
.docs-prose :deep(a) {
  color: var(--primary);
  text-underline-offset: 4px;
}
.docs-prose :deep(a:hover) {
  text-decoration: underline;
}
.docs-prose :deep(code) {
  font-family: var(--font-mono);
  font-size: 0.85em;
  padding: 0.1em 0.35em;
  border-radius: 4px;
  background: var(--muted);
}
.docs-prose :deep(pre) {
  position: relative;
  overflow-x: auto;
  margin: 1rem 0;
  padding: 1rem 3.5rem 1rem 1rem;
  font-size: 12.5px;
  line-height: 1.6;
  font-family: var(--font-mono);
  background: color-mix(in oklab, var(--background) 70%, #000);
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.docs-prose :deep(pre code) {
  padding: 0;
  background: none;
  font-size: inherit;
}
.docs-prose :deep(.docs-copy) {
  position: absolute;
  top: 0.5rem;
  right: 0.5rem;
  padding: 0.15rem 0.5rem;
  border: 1px solid var(--border);
  border-radius: 6px;
  font-size: 11px;
  color: var(--muted-foreground);
  background: var(--card);
}
.docs-prose :deep(.docs-copy:hover) {
  color: var(--foreground);
}
.docs-prose :deep(table) {
  display: block;
  overflow-x: auto;
  border-collapse: collapse;
  font-size: 0.85rem;
}
.docs-prose :deep(th),
.docs-prose :deep(td) {
  padding: 0.45rem 0.75rem;
  border: 1px solid var(--border);
  text-align: left;
  vertical-align: top;
}
.docs-prose :deep(th) {
  background: var(--card);
  font-weight: 600;
}
.docs-prose :deep(blockquote) {
  margin: 1rem 0;
  padding-left: 1rem;
  border-left: 3px solid var(--border);
  color: var(--muted-foreground);
}
</style>
