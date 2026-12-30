import { prefix, type Lang } from './i18n';
import { source } from './source';

/** The pages of the docs in menu order, for the footer. */
export function pagesOf(lang: Lang) {
  return source
    .getPageTree(lang)
    .children.flatMap((node) => (node.type === 'page' && typeof node.name === 'string' ? [{ href: node.url, label: node.name }] : []));
}

/** The landing page in this language. */
export const homeOf = (lang: Lang) => prefix(lang) || '/';
