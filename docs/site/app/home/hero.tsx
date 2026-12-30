import { Button, Command, FirstWords, Lines } from '@/kit';
import { prefix, type Lang } from '@/lib/i18n';
import { install } from '@/lib/site';
import type { Copy } from './copy';
import { Graph } from './graph';

export function Hero({ lang, words }: { lang: Lang; words: Copy }) {
  return (
    <header className="k-wide hero">
      <FirstWords>{words.phrase}</FirstWords>
      <h1 className="k-hero-title">
        <Lines of={words.lines} stroke />
      </h1>
      <p className="k-lead">{words.lead}</p>
      <div className="hero-act">
        <Command text={install} copy={words.copy} copied={words.copied} />
        <Button main size="large" href={`${prefix(lang)}/docs`}>
          {words.read}
        </Button>
      </div>
      <Graph words={words.graph} />
    </header>
  );
}
