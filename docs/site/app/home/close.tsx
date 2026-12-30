import { Clay, Command, Part } from '@/kit';
import { clay } from '@/kit/clay-pieces';
import { install } from '@/lib/site';
import type { Copy } from './copy';

export function Close({ words }: { words: Copy }) {
  const commands = [install, 'shinsoku init', 'shinsoku run --dry'];
  return (
    <div className="k-wide close">
      <Clay piece={clay.gears} size="clamp(9rem, 20vw, 13rem)" />
      <Part id="install" title={words.close.title} say={words.close.say}>
        <div className="close-commands">
          {commands.map((text) => (
            <Command key={text} text={text} copy={words.copy} copied={words.copied} />
          ))}
        </div>
        <p className="close-note">{words.needs}</p>
        <p className="close-note">{words.close.name}</p>
      </Part>
    </div>
  );
}
