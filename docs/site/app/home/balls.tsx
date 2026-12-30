import { vars } from '@/kit';
import { home, journey, pace, roots, type Branch, type SampleFile, type Stop, type TaskName } from './rule';

const LAST = 4;

const ms = (time: number) => `${time}ms`;

type WayProps = { branch: Branch; stops: Map<TaskName, Stop>; from: number; middle: number; deep: number; parts?: number | undefined };

/** The way to one task, over the one before it. All that follows moves along, so balls on one way look like one and part where the graph does. */
function Way({ branch: { name, lane, lanes, next }, stops, from, middle, deep, parts }: WayProps) {
  const own = lane + (lanes - 1) / 2;
  const { at, go } = stops.get(name)!;
  return (
    <span className="graph-way" style={vars({ '--from': ms(from), '--aside': own - middle, [`--turn-${deep}`]: ms(from) })}>
      <span className="graph-push" style={vars({ '--at': ms(at), '--beats': (go - at) / pace.beat })}>
        {next.length ? (
          next.map((one, at) => <Way key={one.name} branch={one} stops={stops} from={go} middle={own} deep={deep + 1} parts={at ? go : parts} />)
        ) : (
          <span className="graph-way graph-last" style={vars({ '--from': ms(go), [`--turn-${LAST}`]: ms(go) })}>
            <span className="graph-ball" style={vars({ '--end': ms(go + pace.slab), ...(parts === undefined ? {} : { '--parts': ms(parts) }) })}>
              <i />
            </span>
          </span>
        )}
      </span>
    </span>
  );
}

/** The ball of one run: it leaves the command, passes every task and is pressed into the last ones. The next ball then waits in its place. */
export function Balls({ file, start, gone }: { file: SampleFile; start: number; gone: boolean }) {
  const stops = journey(file, start);
  const end = Math.max(...[...stops.values()].map(({ go }) => go)) + pace.slab;
  return (
    <div className="graph-balls" aria-hidden="true" data-gone={gone || undefined} style={vars({ '--start': ms(start) })}>
      <span className="graph-ball graph-next" style={vars({ '--end': ms(end) })}>
        <i />
      </span>
      {roots.map((branch, at) => (
        <Way key={branch.name} branch={branch} stops={stops} from={start} middle={home} deep={1} parts={at ? start : undefined} />
      ))}
    </div>
  );
}
