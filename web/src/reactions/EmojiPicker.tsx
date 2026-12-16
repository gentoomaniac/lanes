import { useEffect, useMemo, useState } from "react";

interface EmojiGroup {
  group: string;
  emoji: [emoji: string, name: string][];
}

/** The common reactions, shown first and without searching. */
const CURATED: [emoji: string, name: string][] = [
  ["👍", "thumbs up"],
  ["👎", "thumbs down"],
  ["❤️", "red heart"],
  ["🎉", "party popper"],
  ["😄", "grinning face with smiling eyes"],
  ["😮", "face with open mouth"],
  ["😢", "crying face"],
  ["🙏", "folded hands"],
  ["👀", "eyes"],
  ["🚀", "rocket"],
  ["✅", "check mark button"],
  ["🔥", "fire"],
];

const SKIN_TONES = /[\u{1F3FB}-\u{1F3FF}]/u;

/** At most this many results are drawn for a search, so that typing one letter stays quick. */
const MAX_SEARCH_RESULTS = 120;

/**
 * Picks one emoji: a row of common ones, a search over the names of all and the list by group.
 * The list (web/src/emoji/emoji.json, the server's list too) is its own chunk, loaded when the
 * picker first opens. Skin tone variants are left out here; the server accepts them.
 */
export function EmojiPicker({ onPick }: { onPick: (emoji: string) => void }) {
  const [groups, setGroups] = useState<EmojiGroup[] | null>(null);
  const [query, setQuery] = useState("");

  useEffect(() => {
    let isStale = false;
    void import("../emoji/emoji.json").then((module) => {
      if (isStale) return;
      const all = module.default as EmojiGroup[];
      setGroups(all.map((group) => ({ ...group, emoji: group.emoji.filter(([emoji]) => !SKIN_TONES.test(emoji)) })));
    });
    return () => {
      isStale = true;
    };
  }, []);

  const words = useMemo(() => query.toLowerCase().split(/\s+/).filter(Boolean), [query]);
  const found = useMemo(() => {
    if (!groups || words.length === 0) return [];
    const matches = groups.flatMap((group) => group.emoji).filter(([, name]) => words.every((word) => name.includes(word)));
    return matches.slice(0, MAX_SEARCH_RESULTS);
  }, [groups, words]);

  const button = (emoji: string, name: string) => (
    <button key={emoji} type="button" className="emoji-button" title={name} aria-label={name} onClick={() => onPick(emoji)}>
      {emoji}
    </button>
  );

  return (
    <div className="emoji-picker">
      <div className="emoji-curated">{CURATED.map(([emoji, name]) => button(emoji, name))}</div>
      <input type="search" data-autofocus aria-label="Search emoji" placeholder="Search emoji" value={query} onChange={(event) => setQuery(event.target.value)} />
      <div className="emoji-list">
        {!groups && <p className="hint">Loading…</p>}
        {groups && words.length > 0 && (found.length === 0 ? <p className="hint">No emoji found.</p> : <div className="emoji-grid">{found.map(([emoji, name]) => button(emoji, name))}</div>)}
        {groups &&
          words.length === 0 &&
          groups.map((group) => (
            <section key={group.group}>
              <h4>{group.group}</h4>
              <div className="emoji-grid">{group.emoji.map(([emoji, name]) => button(emoji, name))}</div>
            </section>
          ))}
      </div>
    </div>
  );
}
