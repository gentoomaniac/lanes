import { useState, type FormEvent } from "react";
import { api } from "../../api";
import { useAttempt, useBoard } from "../BoardContext";
import { SettingsSection } from "./SettingsSection";

/** The board's short name, the LT of LT-42; the owner renames it and drops its old names. */
export function SlugSection() {
  const { view, isOwner, patchBoard, reload } = useBoard();
  const attempt = useAttempt();
  const [slug, setSlug] = useState(view.board.slug);
  const isChanged = slug.trim().toUpperCase() !== view.board.slug;

  const rename = (event: FormEvent) => {
    event.preventDefault();
    void attempt(async () => {
      await patchBoard({ slug: slug.trim() });
      await reload();
      setSlug(slug.trim().toUpperCase());
    });
  };

  const dropAlias = (alias: string) =>
    attempt(async () => {
      await api.delete(`/boards/${view.board.id}/slugs/${alias}`);
      await reload();
    });

  return (
    <SettingsSection title="Short name">
      <form className="row" onSubmit={rename}>
        <input
          aria-label="Short name"
          value={slug}
          disabled={!isOwner}
          maxLength={10}
          pattern="[A-Za-z][A-Za-z0-9]{1,9}"
          title={isOwner ? "2 to 10 letters and digits, starting with a letter" : "Only the owner renames the board"}
          onChange={(event) => setSlug(event.target.value)}
        />
        <button className="button" disabled={!isOwner || !isChanged}>
          Rename
        </button>
      </form>
      <p className="hint">
        The cards of this board are called {view.board.slug}-1, {view.board.slug}-2, … Only members of the board can open them by that name; the addresses with the board's
        id work for everybody who may read it.
      </p>
      {view.slug_aliases.length > 0 && (
        <>
          <h3>Old names</h3>
          <p className="hint">They still lead here. A board keeps at most 10; drop one to make room for the next rename.</p>
          <ul className="member-list">
            {view.slug_aliases.map((alias) => (
              <li key={alias} className="member-row">
                <code>{alias}</code>
                <button className="button" aria-label={`Drop ${alias}`} onClick={() => void dropAlias(alias)}>
                  Drop
                </button>
              </li>
            ))}
          </ul>
        </>
      )}
    </SettingsSection>
  );
}
