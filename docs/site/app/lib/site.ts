import { member } from '../../src/family';
import type { Lang } from './i18n';

/** What is of this project alone. `product` picks the accent: undefined is lime, or mitoshi, bench, setsuzoku. */
export const site = {
  id: 'shinsoku',
  name: member('shinsoku').name,
  repo: 'https://github.com/versatile-sh/shinsoku',
  org: 'https://github.com/versatile-sh',
  url: member('shinsoku').url,
  systems: 'Linux, macOS, Windows',
  language: 'Go',
  headline: { en: 'shinsoku: a task runner that skips what did not change', pt: 'shinsoku: executor de tarefas que pula o que não mudou' },
  picture: 'shinsoku: run what changed, skip what did not',
  product: undefined as string | undefined,
  updated: '2026-12-29',
} as const;

/** The command that installs the program. */
export const install = 'go install github.com/versatile-sh/shinsoku/cmd/shinsoku@latest';

/** The words of the parts around a page: header, footer, menu and the page not found. */
export const words = {
  pt: {
    search: 'Buscar',
    menu: 'Menu',
    close: 'Fechar',
    theme: 'Tema escuro',
    language: 'Idioma',
    code: 'Código no GitHub',
    docsMenu: 'Páginas da documentação',
    skip: 'Pular para o conteúdo',
    by: `${site.name} é feito por`,
    docs: 'Documentação',
    reference: 'Referência',
    project: 'Projeto',
    notFound: 'Página não encontrada',
    back: 'Voltar para a documentação',
    repo: 'Repositório',
    docsWay: 'Documentação',
    cacheWay: 'Cache',
    commandsWay: 'Comandos',
    org: 'Organização no GitHub',
  },
  en: {
    search: 'Search',
    menu: 'Menu',
    close: 'Close',
    theme: 'Dark theme',
    language: 'Language',
    code: 'Source on GitHub',
    docsMenu: 'Pages of the docs',
    skip: 'Skip to content',
    by: `${site.name} is built by`,
    docs: 'Docs',
    reference: 'Reference',
    project: 'Project',
    notFound: 'Page not found',
    back: 'Back to the docs',
    repo: 'Repository',
    docsWay: 'Docs',
    cacheWay: 'Result cache',
    commandsWay: 'Commands',
    org: 'GitHub organization',
  },
} satisfies Record<Lang, object>;
