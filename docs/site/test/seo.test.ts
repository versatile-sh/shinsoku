import { expect, test } from "bun:test";
import { docsSeo, homeSeo } from "../app/lib/seo";
import { site } from "../app/lib/site";

test("the landing page names its canonical address, both languages and the program", () => {
  const tags = homeSeo("pt");
  expect(tags).toContainEqual({ tagName: "link", rel: "canonical", href: `${site.url}/pt` });
  expect(tags).toContainEqual({ tagName: "link", rel: "alternate", hrefLang: "en", href: `${site.url}/` });
  const program = expect.objectContaining({ "@id": `${site.url}/#software`, license: "https://opensource.org/licenses/MIT" });
  expect(tags).toContainEqual({ "script:ld+json": expect.objectContaining({ "@graph": expect.arrayContaining([program]) }) });
});

test("a page of the docs names its English address as the original at both of its addresses, and its Markdown twin", () => {
  const tags = docsSeo({ path: "/docs/cache", title: "t", description: "d", updated: "2026-12-29" });
  expect(tags).toContainEqual({ tagName: "link", rel: "canonical", href: `${site.url}/docs/cache` });
  expect(tags).toContainEqual({ tagName: "link", rel: "alternate", type: "text/markdown", href: `${site.url}/docs/cache.md` });
  expect(tags).toContainEqual({ title: "t · shinsoku" });
  expect(tags.filter((tag) => "hrefLang" in tag)).toEqual([]);
});
