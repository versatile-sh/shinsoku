import type { ComponentProps, ReactNode } from 'react';
import { useLocation } from 'react-router';
import { useSearchContext } from 'fumadocs-ui/contexts/search';
import { Logo } from '@/components/logo';
import { KitLink, RoundButton, SiteHeader as Header } from '@/kit';
import { prefix } from '@/lib/i18n';
import { homeOf } from '@/lib/pages';
import { appName, repoUrl } from '@/lib/shared';
import { words } from '@/lib/site';
import { useLang } from '@/lib/use-lang';

/** The header of every page, in the docs and outside them. */
export function SiteHeader({ leading, ...rest }: ComponentProps<'header'> & { leading?: ReactNode }) {
  const lang = useLang();
  const here = useLocation().pathname.replace(/^\/pt(?=\/|$)/, '').replace(/\/+$/, '') || '/';
  const { setOpenSearch } = useSearchContext();
  const w = words[lang];
  return (
    <Header
      {...rest}
      leading={leading}
      brand={
        <KitLink className="k-brand" href={homeOf(lang)} aria-label={`versatile ${appName}`}>
          <Logo />
        </KitLink>
      }
      ways={[
        { page: '/docs', label: w.docsWay },
        { page: '/docs/cache', label: w.cacheWay },
        { page: '/docs/commands', label: w.commandsWay },
      ].map(({ page, label }) => ({ href: `${prefix(lang)}${page}`, label, current: here === page }))}
      words={w}
      tools={<RoundButton icon="magnifying-glass" label={w.search} onClick={() => setOpenSearch(true)} />}
      tongues={[
        { href: here, tag: 'en', name: 'English', short: 'EN', current: lang === 'en' },
        { href: `/pt${here === '/' ? '' : here}`, tag: 'pt-BR', name: 'Português', short: 'PT', current: lang === 'pt' },
      ]}
      code={repoUrl}
    />
  );
}
