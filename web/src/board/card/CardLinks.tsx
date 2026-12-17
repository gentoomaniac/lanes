import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useLocation } from "react-router";
import { api } from "../../api";
import { CardPicker, type CardPickerHandle } from "../../components/CardPicker";
import { Icon } from "../../components/Icon";
import { Popover } from "../../components/Popover";
import type { CardDetail, CardLink, LinkType } from "../../types";
import { useLoad } from "../../useLoad";
import { useAttempt, useBoard } from "../BoardContext";

/** One way to add a link: a type read from this card's end ("blocks" or "is blocked by"). */
interface LinkChoice {
  typeId: string;
  direction: "outward" | "inward";
  name: string;
}

function choicesOf(types: LinkType[]): LinkChoice[] {
  return types.flatMap((type) => {
    const outward: LinkChoice = { typeId: type.id, direction: "outward", name: type.outward_name };
    return type.symmetric ? [outward] : [outward, { typeId: type.id, direction: "inward", name: type.inward_name }];
  });
}

/** Links of the card, grouped by the name seen from it, and the button to add one. */
export function CardLinks({ card }: { card: CardDetail }) {
  const { canEdit, reload, subscribe } = useBoard();
  const attempt = useAttempt();
  const { search } = useLocation();

  const { data: loadedLinks, error: loadError, reload: refresh } = useLoad<CardLink[]>(`/cards/${card.id}/links`);
  // A failed load shows an empty list, so that the card can still get its first link.
  const links = loadedLinks ?? (loadError ? [] : null);
  useEffect(
    () =>
      subscribe((event) => {
        const isForThisCard = event.type === "card.links" && (!event.card_id || event.card_id === card.id);
        if (isForThisCard || event.type === "board.updated" || event.type === "resync") void refresh();
      }),
    [subscribe, card.id, refresh],
  );

  /** Our own changes cause no event for this tab, so the board's badges are refetched by hand. */
  const afterChange = async () => {
    await Promise.all([refresh(), reload()]);
  };

  const removeLink = (link: CardLink) =>
    attempt(async () => {
      await api.delete(`/card-links/${link.id}`);
      await afterChange();
    });

  if (!links || (links.length === 0 && !canEdit)) return null;
  const groups = [...new Set(links.map((link) => link.name))];

  return (
    <section className="card-section card-links">
      <h3>
        <Icon name="link" size={16} /> Linked cards
        {canEdit && (
          <Popover button="Add link" buttonClassName="button card-links-add" title="Add link">
            {(close) => (
              <AddLink
                card={card}
                onAdded={() => {
                  close();
                  void afterChange();
                }}
              />
            )}
          </Popover>
        )}
      </h3>
      {links.length === 0 && <p className="hint">No linked cards.</p>}
      {groups.map((name) => (
        <div key={name} className="link-group">
          <h4>{name}</h4>
          <ul className="link-list">
            {links
              .filter((link) => link.name === name)
              .map((link) => (
                <li key={link.id} className="link-row">
                  <span className={`link-done ${link.other.done ? "is-done" : ""}`} title={link.other.done ? "Done" : "Not done"} role="img" aria-label={link.other.done ? "Done" : "Not done"}>
                    {link.other.done && <Icon name="check" size={12} />}
                  </span>
                  {link.other.hidden ? (
                    <span className="link-title hidden-card">Hidden card</span>
                  ) : (
                    <>
                      <Link className="link-title" to={{ pathname: `/b/${link.other.board_id}/c/${link.other.id}`, search }}>
                        {link.other.marker && <span className="card-marker">{link.other.marker}</span>}
                        {link.other.ref && <span className="card-ref">{link.other.ref} </span>}
                        {link.other.title}
                      </Link>
                      <span className="link-where">
                        {link.other.board_title} / {link.other.list_title}
                      </span>
                    </>
                  )}
                  {canEdit && (
                    <button className="icon-button" onClick={() => void removeLink(link)} aria-label={`Remove link: ${link.name} ${link.other.title ?? "hidden card"}`} title="Remove link">
                      <Icon name="close" size={14} />
                    </button>
                  )}
                </li>
              ))}
          </ul>
        </div>
      ))}
    </section>
  );
}

function AddLink({ card, onAdded }: { card: CardDetail; onAdded: () => void }) {
  const attempt = useAttempt();
  const { data: linkTypes } = useLoad<LinkType[]>(`/link-types?board_id=${card.board_id}`, []);
  const choices = useMemo(() => choicesOf(linkTypes), [linkTypes]);
  const [choiceIndex, setChoiceIndex] = useState(0);
  const [query, setQuery] = useState("");
  const pickerRef = useRef<CardPickerHandle>(null);

  const add = (otherCardId: string) =>
    attempt(async () => {
      const choice = choices[choiceIndex];
      if (!choice) return;
      await api.post(`/cards/${card.id}/links`, { link_type_id: choice.typeId, direction: choice.direction, other_card_id: otherCardId });
      onAdded();
    });

  return (
    <div className="stack add-link">
      <label>
        This card…
        <select value={choiceIndex} onChange={(event) => setChoiceIndex(Number(event.target.value))}>
          {choices.map((choice, index) => (
            <option key={`${choice.typeId}-${choice.direction}`} value={index}>
              {choice.name}
            </option>
          ))}
        </select>
      </label>
      <div className="completion-anchor">
        <label>
          …this card
          <input
            autoFocus
            placeholder="Search cards by title"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={(event) => pickerRef.current?.handleKeyDown(event)}
          />
        </label>
        <div className="completion-popover">
          <CardPicker ref={pickerRef} query={query} onPick={(picked) => void add(picked.id)} />
        </div>
      </div>
    </div>
  );
}
