import { KitLink, Part } from '@/kit';
import { prefix, type Lang } from '@/lib/i18n';
import type { Copy } from './copy';

const pages = ['watch', 'commands', 'filter', 'commands', 'commands', 'remote-cache'];

export function Beyond({ lang, words }: { lang: Lang; words: Copy['beyond'] }) {
  return (
    <Part id="beyond" title={words.title} say={words.say} className="k-wide">
      <ul className="commands">
        {words.rows.map(([command, value], at) => (
          <li key={command}>
            <KitLink href={`${prefix(lang)}/docs/${pages[at]}`}>
              <code>{command}</code>
              <span>{value}</span>
            </KitLink>
          </li>
        ))}
      </ul>
      <p className="limits">
        {words.limits} <KitLink href={`${prefix(lang)}/docs/limits`}>{words.more}</KitLink>
      </p>
    </Part>
  );
}
