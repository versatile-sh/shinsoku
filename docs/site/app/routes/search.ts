import { createFromSource } from 'fumadocs-core/search/server';
import { source } from '@/lib/source';

const server = createFromSource(source);

/** Writes the search index at build time; the browser searches it with no server behind it. */
export async function loader() {
  return server.staticGET();
}
