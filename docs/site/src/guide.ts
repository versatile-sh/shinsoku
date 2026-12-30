import { install, site } from '../app/lib/site';
import type { Guide } from './find';

/** What llms.txt says of shinsoku before its pages. Each line is a fact of the README. */
export const guide: Omit<Guide, 'sections'> = {
  id: site.id,
  repo: site.repo,
  good: [
    'A check made of many commands: they run side by side, and each one starts when the commands it needs have passed.',
    'Go projects: a task that names its Go packages is keyed by the files of those packages and of what they import, so an edit elsewhere does not run it again.',
    'JavaScript workspaces of npm, pnpm, yarn and bun, also with the `turbo.json` they already have.',
    'A cache that is not taken on faith: a stored result is served only after it has agreed with real runs, as many times in a row as you say. Without that number nothing is cached.',
  ],
  not: [
    'Splitting one test suite into parts or over several machines. That is the work of a test coordinator, such as vtc.',
    'A choice by speed: no benchmark of shinsoku is published yet.',
    'The daemon on macOS or Windows: it runs on Linux only, and the interactive interface needs Linux or macOS.',
  ],
  install: [`\`${install}\`, with Go 1.27 or later.`],
};
