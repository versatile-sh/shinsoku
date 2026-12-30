import { Family, SiteFooter as Footer } from '@/kit';
import { clay } from '@/kit/clay-pieces';
import type { Lang } from '@/lib/i18n';
import { pagesOf } from '@/lib/pages';
import { PHRASE } from '@/lib/phrase';
import { orgUrl, repoUrl } from '@/lib/shared';
import { words } from '@/lib/site';

/** The foot of every page: who makes it, where everything is, the other products and the phrase of the site. */
export function SiteFooter({ lang }: { lang: Lang }) {
  const w = words[lang];
  return (
    <Footer
      say={
        <p>
          {w.by} <a href="https://versatile.sh">versatile.sh</a>
        </p>
      }
      round={[{ href: orgUrl, icon: 'github-logo', label: 'GitHub' }]}
      columns={[
        { title: w.docs, ways: pagesOf(lang).slice(0, 7) },
        { title: w.reference, ways: pagesOf(lang).slice(7) },
        { title: w.project, ways: [{ href: repoUrl, label: w.repo }, { href: orgUrl, label: w.org }] },
      ]}
      outline={PHRASE.name}
    >
      <Family lang={lang} pieces={{ versatile: clay.ballTiny, vxc: clay.platypusTiny, live: clay.cameraTiny, mitoshi: clay.binocularsTiny }} />
    </Footer>
  );
}
