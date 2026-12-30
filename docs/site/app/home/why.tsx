import { Facts, KitLink, Part } from '@/kit';
import { Panes } from '@/kit/segmented';
import { prefix, type Lang } from '@/lib/i18n';
import type { Copy } from './copy';

const explain = `$ shinsoku explain test-api
test-api  miss: changed since the entry of run 20261229T211342Z-5837cfc-parallel (2026-12-29T21:13:43Z):
  need build-api changed
  api/api.go changed`;

const during = `$ shinsoku run --why
why      build-api  api/api.go changed
why      vet-api  need build-api changed (and 1 more; shinsoku explain vet-api lists them)
why      test-api  need build-api changed (and 1 more; shinsoku explain test-api lists them)
PASSED in 400ms (3 ran, 4 cached, 0 unaffected)`;

const json = `$ shinsoku explain test-api --json
"differences": [
  {"class": "need", "name": "build-api", "change": "changed",
   "line": "need build-api changed"},
  {"class": "file", "name": "api/api.go", "change": "changed",
   "line": "api/api.go changed"}
]`;

const Output = ({ text }: { text: string }) => (
  <pre className="output" tabIndex={0}>
    {text}
  </pre>
);

export function Why({ lang, words }: { lang: Lang; words: Copy['why'] }) {
  return (
    <Part id="why" title={words.title} say={words.say} className="k-wide">
      <div className="why">
        <Panes
          label={words.panes}
          className="why-panes"
          panes={[
            { value: 'explain', label: 'explain', pane: <Output text={explain} /> },
            { value: 'why', label: 'run --why', pane: <Output text={during} /> },
            { value: 'json', label: '--json', pane: <Output text={json} /> },
          ]}
        />
        <div className="why-facts">
          <Facts items={[words.names as [string, string], words.runs as [string, string]]} />
          <p>
            <KitLink href={`${prefix(lang)}/docs/explain`}>{words.more}</KitLink>
          </p>
        </div>
      </div>
    </Part>
  );
}
