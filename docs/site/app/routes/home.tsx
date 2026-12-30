import { Suspense } from 'react';
import type { Route } from './+types/home';
import '@/home/hero.css';
import '@/home/home.css';
import { PageShell } from '@/components/page-shell';
import { Beyond } from '@/home/beyond';
import { Close } from '@/home/close';
import { copy } from '@/home/copy';
import { Hero } from '@/home/hero';
import { Move } from '@/home/move';
import { TrustDemo } from '@/home/trust-demo';
import { Why } from '@/home/why';
import { langOf } from '@/lib/i18n';
import { homeSeo } from '@/lib/seo';

function languageOf(param: string | undefined) {
  if (param && param !== 'pt') throw new Response('Not found', { status: 404 });
  return langOf(param);
}

export function loader({ params }: Route.LoaderArgs) {
  return { lang: languageOf(params.lang) };
}

export function clientLoader({ params }: Route.ClientLoaderArgs) {
  return { lang: languageOf(params.lang) };
}

export function meta({ loaderData }: Route.MetaArgs) {
  return homeSeo(loaderData?.lang ?? 'en');
}

export default function Home({ loaderData: { lang } }: Route.ComponentProps) {
  const words = copy[lang];
  return (
    <PageShell>
      <Hero lang={lang} words={words} />
      <Suspense>
        <TrustDemo lang={lang} words={words.trust} />
      </Suspense>
      <Suspense>
        <Why lang={lang} words={words.why} />
      </Suspense>
      <Suspense>
        <Move lang={lang} words={words.move} />
      </Suspense>
      <Suspense>
        <Beyond lang={lang} words={words.beyond} />
      </Suspense>
      <Suspense>
        <Close words={words} />
      </Suspense>
    </PageShell>
  );
}
