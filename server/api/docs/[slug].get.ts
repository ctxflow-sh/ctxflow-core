import { DOC_PAGES, type RenderedDoc } from "#shared/docs";

/** A customer guide as HTML. Public: the guides are linked before sign-up. */
export default defineEventHandler(async (event): Promise<RenderedDoc> => {
  const slug = getRouterParam(event, "slug");
  const page = DOC_PAGES.find((p) => p.slug === slug);
  const source =
    page === undefined
      ? null
      : await useStorage("assets:docs").getItem(page.file);
  if (page === undefined || typeof source !== "string") {
    throw createError({ statusCode: 404, statusMessage: "Guide not found" });
  }
  return { slug: page.slug, title: page.title, html: renderMarkdown(source) };
});
