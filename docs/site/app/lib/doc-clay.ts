import type { ClayPiece } from '@/kit';
import { clay } from '@/kit/clay-pieces';

const pieces: Record<string, { piece: ClayPiece; size?: string }> = {
  '': { piece: clay.toolbox, size: '7.5rem' },
  tasks: { piece: clay.flag, size: '6rem' },
  cache: { piece: clay.padlock, size: '6rem' },
  explain: { piece: clay.magnifier, size: '6rem' },
  filter: { piece: clay.funnel, size: '6rem' },
  workspaces: { piece: clay.pegboard, size: '7rem' },
  migrate: { piece: clay.signpost, size: '6rem' },
  watch: { piece: clay.hourglass, size: '6rem' },
  commands: { piece: clay.clipboard, size: '6rem' },
  configuration: { piece: clay.gears, size: '7rem' },
  'remote-cache': { piece: clay.plug, size: '6rem' },
  'how-it-works': { piece: clay.key, size: '6rem' },
  limits: { piece: clay.cone, size: '6rem' },
};

/** The clay object that opens a page of the docs, by slug. */
export const clayOf = (slug: string) => pieces[slug];
