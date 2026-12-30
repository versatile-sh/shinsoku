import { KitLink, Part } from '@/kit';
import { prefix, type Lang } from '@/lib/i18n';
import type { Copy } from './copy';

const turbo = `{
  "tasks": {
    "build": {"dependsOn": ["^build"], "outputs": []},
    "test": {"dependsOn": ["build"]}
  }
}`;

const listed = `$ shinsoku ls
check: 4 tasks
  ui#build   dir packages/ui  run npm run build
  web#build  needs ui#build  dir apps/web  run npm run build
  ui#test    needs ui#build  dir packages/ui  run npm run test
  web#test   needs web#build  dir apps/web  run npm run test
workspace: npm, 2 packages
  ui   packages/ui
  web  apps/web     needs ui`;

export function Move({ lang, words }: { lang: Lang; words: Copy['move'] }) {
  return (
    <Part id="move" title={words.title} say={words.say} at="start" className="k-wide">
      <div className="move">
        <figure>
          <figcaption>{words.file}</figcaption>
          <pre className="output" tabIndex={0}>
            {turbo}
          </pre>
        </figure>
        <figure>
          <figcaption>{words.listed}</figcaption>
          <pre className="output" tabIndex={0}>
            {listed}
          </pre>
        </figure>
      </div>
      <dl className="rows">
        {words.rows.map(([name, value]) => (
          <div key={name}>
            <dt>{name}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
      <p className="more">
        <KitLink href={`${prefix(lang)}/docs/migrate`}>{words.more}</KitLink>
      </p>
    </Part>
  );
}
