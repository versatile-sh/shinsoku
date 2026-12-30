import { useReducer, useRef } from 'react';
import { Badge, Button, Card, Clay, Count, cx, KitLink, Part, playAgain, Swap, vars } from '@/kit';
import { clay } from '@/kit/clay-pieces';
import { prefix, type Lang } from '@/lib/i18n';
import type { Copy } from './copy';
import { needed, said, start, step, type Line, type Move } from './trust';

const moves: readonly Move[] = ['other', 'same', 'fail'];

const states = [
  { value: 'untrusted', show: <Badge tone="wait">untrusted</Badge> },
  { value: 'trusted', show: <Badge tone="good">trusted</Badge> },
];

const places = Array.from({ length: needed }, (_, at) => at);

/** What a run does to the wall: it is stamped, proves nothing, takes every tile away, or is served from the store. */
const didOf = ({ decision, move, counted }: Line) => (decision === 'served' ? 'served' : counted ? 'counted' : move === 'fail' ? 'failed' : move === 'first' ? undefined : 'ignored');

/** Runs of one task, one button each: every agreement that counts is stamped as a tile, and a disagreement takes the tiles away. */
function Ledger({ words }: { words: Copy['trust'] }) {
  const [trust, act] = useReducer((state: typeof start, move: Move | 'reset') => (move === 'reset' ? start : step(state, move)), start);
  const tiles = useRef<HTMLSpanElement>(null);
  const stamp = useRef<HTMLSpanElement>(null);
  const trusted = trust.streak >= needed;
  const run = (move: Move) => {
    act(move);
    requestAnimationFrame(() => playAgain(trusted ? tiles.current : stamp.current));
  };
  return (
    <div className="trust k-stage">
      <ul className="trust-moves">
        {moves.map((move) => (
          <li key={move}>
            <Button disabled={move === 'fail' && trusted} onClick={() => run(move)}>
              {words.moves[move][0]}
            </Button>
            <p>{words.moves[move][1]}</p>
          </li>
        ))}
        <li>
          <Button quiet onClick={() => act('reset')}>
            {words.reset}
          </Button>
        </li>
      </ul>
      <div className="trust-proof">
        <div className="trust-wall" data-did={didOf(trust.log.at(-1)!)} data-full={trusted || undefined} style={vars({ '--streak': trust.streak })} aria-hidden="true">
          <span className="trust-places" ref={tiles}>
            {places.map((at) => (
              <span key={at} className="trust-place" style={vars({ '--i': at })}>
                <span className="k-tile" data-tone="pigment" data-on={at < trust.streak || undefined} />
              </span>
            ))}
          </span>
          <span className="trust-stamp">
            <span ref={stamp}>
              <Clay piece={clay.stamp} size="100%" />
            </span>
          </span>
        </div>
        <div className="trust-streak" aria-live="polite">
          <b>
            <Count>{String(trust.streak)}</Count> / {needed}
          </b>
          <span>{words.streak}</span>
          <Swap value={trusted ? 'trusted' : 'untrusted'} of={states} />
        </div>
      </div>
      <Card className="trust-card">
        <ol className="trust-log" aria-live="polite">
          {trust.log.slice(-4).map((line) => (
            <li key={line.at} className={cx(line.decision === 'served' && 'trust-served')}>
              <code>
                <b>{line.decision}</b> {said(line)}
              </code>
              <span>
                {line.move === 'first' ? words.first : words.moves[line.move][0]}
                {line.decision === 'shadow' ? `, ${line.counted ? words.counted : words.ignored}` : ''}
              </span>
            </li>
          ))}
        </ol>
      </Card>
    </div>
  );
}

export function TrustDemo({ lang, words }: { lang: Lang; words: Copy['trust'] }) {
  return (
    <Part id="trust" title={words.title} say={words.say} className="k-wide">
      <Ledger words={words} />
      <div className="after">
        <Clay piece={clay.padlockTiny} size="3.5rem" />
        <p>
          {words.reads} <KitLink href={`${prefix(lang)}/docs/cache`}>{words.more}</KitLink>
        </p>
      </div>
    </Part>
  );
}
