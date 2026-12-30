/** How many agreements the sample asks for: `cache: {agreements: 3}`. */
export const needed = 3;

export type Move = 'other' | 'same' | 'fail';

export type Line = { at: number; move: Move | 'first'; decision: 'absent' | 'shadow' | 'served'; streak: number; counted: boolean };

export type Trust = { tree: number; entryTree: number; counted: readonly number[]; streak: number; log: readonly Line[] };

/** The cache after the first run of a task: the result is stored and nothing has agreed with it yet. */
export const start: Trust = {
  tree: 0,
  entryTree: 0,
  counted: [],
  streak: 0,
  log: [{ at: 0, move: 'first', decision: 'absent', streak: 0, counted: false }],
};

/**
 * One more run of the task with the same key, by the rule of `core/cache/verdict.go`: an agreement counts once per
 * tree and only on a tree other than the stored entry's, a disagreement resets the streak, and a trusted hit runs
 * nothing.
 */
export function step(trust: Trust, move: Move): Trust {
  const tree = move === 'same' ? trust.tree : trust.tree + 1;
  const served = trust.streak >= needed;
  const counted = !served && move !== 'fail' && tree !== trust.entryTree && !trust.counted.includes(tree);
  const streak = served ? trust.streak : move === 'fail' ? 0 : trust.streak + (counted ? 1 : 0);
  const line: Line = { at: trust.log.length, move, decision: served ? 'served' : 'shadow', streak: trust.streak, counted };
  return {
    tree,
    entryTree: served || move === 'fail' ? trust.entryTree : tree,
    counted: counted ? [...trust.counted, tree] : trust.counted,
    streak,
    log: [...trust.log, line],
  };
}

/** The words `shinsoku run` prints for one decision. */
export function said({ decision, streak }: Line): string {
  if (decision === 'absent') return 'no entry for this key';
  if (decision === 'served') return `hit trusted (${streak} agreements in a row)`;
  return `hit, but not trusted yet (${streak} agreements in a row, the cache needs ${needed}): it runs and is checked`;
}
