import { useState } from 'react';
import { Clay, Count, Swap, vars } from '@/kit';
import { Segmented } from '@/kit/segmented';
import { clay } from '@/kit/clay-pieces';
import { Balls } from './balls';
import type { Copy } from './copy';
import { branches, files, journey, pace, rerun, total, type Branch, type SampleFile, type Stop } from './rule';

const FIRST = 500;
const AGAIN = 140;
const TRUSTED = 'hit trusted';

const clock = vars({
  '--leave': `${pace.leave}ms`,
  '--over': `${pace.slab}ms`,
  '--leg': `${pace.slab + pace.groove}ms`,
  '--beat': `${pace.beat}ms`,
});

/** The name of a file, whose folder gives way on a phone. */
function FileName({ file }: { file: SampleFile }) {
  const cut = file.lastIndexOf('/') + 1;
  return (
    <>
      <span className="graph-folder">{file.slice(0, cut)}</span>
      {file.slice(cut)}
    </>
  );
}

const choices = files.map((value) => ({ value, label: <FileName file={value} /> }));
const names = files.map((file) => ({ value: file, show: <FileName file={file} /> }));

const place = ({ wave, lane, lanes }: Branch) => ({ '--wave': wave, '--lane': lane, '--lanes': lanes });

type TaskProps = { branch: Branch; stop: Stop; why: string[] | undefined; ran: SampleFile | undefined; words: Copy['graph'] };

/** One slab of the graph. It keeps its last look until the ball reaches it, then takes the colour of reused or of run. */
function Task({ branch, stop, why, ran, words }: TaskProps) {
  const { name, needs, wave } = branch;
  const after = needs.length ? `${words.after} ${needs.join(', ')}` : '';
  const reasons = [...new Set(files.flatMap((file) => rerun(file).get(name)?.slice(0, 1) ?? []))];
  return (
    <li className="graph-task k-slab" data-state={why ? 'ran' : 'cached'} style={vars({ ...place(branch), '--at': `${stop.at}ms`, '--beats': (stop.go - stop.at) / pace.beat })}>
      <div className="graph-words">
        <code>{name}</code>
        <span className="graph-why">{after}</span>
      </div>
      <p className="k-hidden">
        {words.wave} {wave + 1}, {why ? `${words.runs}: ${why.join(', ')}` : `${words.cached}: ${TRUSTED}`}
      </p>
      <div className="graph-face graph-words k-slab" data-tone="pigment" data-now={!why || undefined} aria-hidden="true">
        <code>{name}</code>
        <small>{words.cached}</small>
        <span className="graph-why">{TRUSTED}</span>
      </div>
      <div className="graph-face graph-words k-slab" data-tone="block" data-now={!!why || undefined} aria-hidden="true">
        <code>{name}</code>
        <small>{words.runs}</small>
        <Swap className="graph-why" value={(ran && rerun(ran).get(name)?.[0]) ?? ''} of={reasons.map((line) => ({ value: line, show: line }))} />
      </div>
    </li>
  );
}

/** The sample task graph in clay. The ball of a run rolls over what is reused and stops where a task has to run; another file sends it another way. */
export function Graph({ words }: { words: Copy['graph'] }) {
  const [runs, setRuns] = useState<readonly SampleFile[]>(['api/api.go']);
  const now = runs.length - 1;
  const file = runs[now]!;
  const startOf = (run: number) => (run ? AGAIN : FIRST);
  const why = rerun(file);
  const stops = journey(file, startOf(now));
  return (
    <>
      <div className="graph k-stage" style={clock}>
        <div className="graph-head">
          <Clay piece={clay.stopwatch} size="5.5rem" className="graph-clay" first />
          <p>{words.touch}</p>
          <Segmented label={words.touch} choices={choices} value={file} onChange={(next) => setRuns((all) => [...all, next])} className="graph-files" />
        </div>
        <div className="graph-board" data-turn={now % 2 ? 'odd' : undefined}>
          {branches.map((branch) => (
            <span key={branch.name} className="graph-groove k-groove" style={vars(place(branch))} aria-hidden="true" />
          ))}
          <div className="graph-root k-slab">
            <code>shinsoku run</code>
            <span className="graph-cup" />
            <Swap className="graph-file" value={file} of={names} />
          </div>
          <ol className="graph-tasks">
            {branches.map((branch) => (
              <Task key={branch.name} branch={branch} stop={stops.get(branch.name)!} why={why.get(branch.name)} ran={runs.filter((one) => rerun(one).has(branch.name)).at(-1)} words={words} />
            ))}
          </ol>
          <p className="graph-sum" aria-live="polite">
            <span>
              <Count>{String(why.size)}</Count>
              <small data-tone="block">{words.ran}</small>
            </span>
            <span>
              <Count>{String(total - why.size)}</Count>
              <small data-tone="pigment">{words.cached}</small>
            </span>
          </p>
          {runs.map((one, run) => (run < now - 1 ? null : <Balls key={run} file={one} start={startOf(run)} gone={run < now} />))}
        </div>
      </div>
      <p className="graph-note">{words.note}</p>
    </>
  );
}
