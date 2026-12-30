/** The files of the sample project that the picture lets you touch. */
export const files = ['api/api.go', 'store/store.go', 'web/src/app.js', 'README.md'] as const;

export type SampleFile = (typeof files)[number];

export type TaskName = 'build-store' | 'lint-web' | 'build-api' | 'test-store' | 'test-web' | 'test-api' | 'vet-api';

type Task = { name: TaskName; needs: readonly TaskName[]; reads: readonly SampleFile[] };

const storeFiles: readonly SampleFile[] = ['store/store.go'];
const apiFiles: readonly SampleFile[] = ['api/api.go', 'store/store.go'];
const webFiles: readonly SampleFile[] = ['web/src/app.js'];

/** The tasks of the sample project, wave by wave: what each one needs and which of the files its key reads. */
export const waves: readonly (readonly Task[])[] = [
  [
    { name: 'build-store', needs: [], reads: storeFiles },
    { name: 'lint-web', needs: [], reads: webFiles },
  ],
  [
    { name: 'build-api', needs: ['build-store'], reads: apiFiles },
    { name: 'test-store', needs: ['build-store'], reads: storeFiles },
    { name: 'test-web', needs: ['lint-web'], reads: webFiles },
  ],
  [
    { name: 'test-api', needs: ['build-api'], reads: apiFiles },
    { name: 'vet-api', needs: ['build-api'], reads: apiFiles },
  ],
];

const tasks = waves.flat();

/**
 * Why each task runs again after one file changed, in the lines `shinsoku explain` prints: a need that runs again,
 * then the file. A task that is not in the result comes from the cache.
 */
export function rerun(file: SampleFile): Map<TaskName, string[]> {
  const why = new Map<TaskName, string[]>();
  for (const { name, needs, reads } of tasks) {
    const lines = needs.filter((need) => why.has(need)).map((need) => `need ${need} changed`);
    if (reads.includes(file)) lines.push(`${file} changed`);
    if (lines.length) why.set(name, lines);
  }
  return why;
}

/** How many tasks the sample has. */
export const total = tasks.length;

/** A task as the picture draws it: it covers the lanes of all that follows it, so the way to each next task is straight. */
export type Branch = { name: TaskName; needs: readonly TaskName[]; wave: number; lane: number; lanes: number; next: readonly Branch[] };

const widthOf = (branches: readonly Branch[]) => branches.reduce((sum, { lanes }) => sum + lanes, 0);

const grow = (from: readonly Task[], wave: number, lane: number): Branch[] =>
  from.reduce<Branch[]>((done, { name, needs }) => {
    const first = lane + widthOf(done);
    const next = grow(tasks.filter((task) => task.needs.includes(name)), wave + 1, first);
    return [...done, { name, needs, wave, lane: first, lanes: Math.max(1, widthOf(next)), next }];
  }, []);

/** The tasks that need nothing, each with all that follows it. */
export const roots: readonly Branch[] = grow(waves[0]!, 0, 1);

/** The middle of all lanes, where the ball waits. */
export const home = (1 + widthOf(roots)) / 2;

const all = (branches: readonly Branch[]): Branch[] => branches.flatMap((branch) => [branch, ...all(branch.next)]);

/** Every task of the picture, wave by wave. */
export const branches: readonly Branch[] = all(roots).sort((one, other) => one.wave - other.wave);

/** The time of the ball in milliseconds: to set off, over one task, through one groove, and for one press on a task that runs. */
export const pace = { leave: 300, slab: 360, groove: 120, beat: 320 } as const;

export type Stop = { at: number; go: number };

/** When the ball reaches each task and when it goes on: a reused task lets it pass at once, one that runs holds it for a few presses. */
export function journey(file: SampleFile, start: number): Map<TaskName, Stop> {
  const why = rerun(file);
  const stops = new Map<TaskName, Stop>();
  for (const { name, needs } of tasks) {
    const at = needs.length ? Math.max(...needs.map((need) => stops.get(need)!.go)) + pace.slab + pace.groove : start + pace.leave;
    stops.set(name, { at, go: why.has(name) ? at + pace.beat * (/^(lint|vet)-/.test(name) ? 2 : 3) : at });
  }
  return stops;
}
