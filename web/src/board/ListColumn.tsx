import { Draggable, Droppable } from "@hello-pangea/dnd";
import { useState } from "react";
import { api, errorMessage } from "../api";
import { Composer } from "../components/Composer";
import { Icon } from "../components/Icon";
import { InlineEdit } from "../components/InlineEdit";
import { Popover } from "../components/Popover";
import type { CardDetail, CardSummary, List } from "../types";
import { useBoard, useBoardDisplay } from "./BoardContext";
import { CardFront } from "./CardFront";
import { cardsOfList, toSummary, upsertCard } from "./model";
import { ListAutomationDialog } from "./ListAutomationDialog";
import { automationMarkTitle, hasAutomationMark } from "./listCleanup";
import { TemplateCardPicker } from "./TemplateCardPicker";
import { setWatching } from "./watching";

export function ListColumn({ list, index, templateCards }: { list: List; index: number; templateCards: CardSummary[] }) {
  const { view, canEdit, canWatch, setView, reload, showError, archiveChanged } = useBoard();
  const { isCardShown, isFiltering } = useBoardDisplay();
  const cards = cardsOfList(view.cards, list.id).filter(isCardShown);
  const [isAutomationOpen, setIsAutomationOpen] = useState(false);
  const isAutomationPaused = list.automation_paused || list.cleanup_paused;

  const rename = async (title: string) => {
    const setTitle = (newTitle: string) =>
      setView((current) => ({ ...current, lists: current.lists.map((item) => (item.id === list.id ? { ...item, title: newTitle } : item)) }));
    const previousTitle = list.title;
    setTitle(title);
    try {
      await api.patch(`/lists/${list.id}`, { title });
    } catch (e) {
      setTitle(previousTitle);
      showError(errorMessage(e));
    }
  };

  const archive = async () => {
    try {
      await api.patch(`/lists/${list.id}`, { archived: true });
      archiveChanged();
      setView((current) => ({ ...current, lists: current.lists.filter((item) => item.id !== list.id), cards: current.cards.filter((card) => card.list_id !== list.id) }));
    } catch (e) {
      showError(errorMessage(e));
    }
  };

  const toggleWatch = async () => {
    const setWatchingLocally = (isWatching: boolean) =>
      setView((current) => ({ ...current, lists: current.lists.map((item) => (item.id === list.id ? { ...item, watching: isWatching } : item)) }));
    const isWatching = !list.watching;
    setWatchingLocally(isWatching);
    try {
      await setWatching("lists", list.id, isWatching);
    } catch (e) {
      setWatchingLocally(!isWatching);
      showError(errorMessage(e));
    }
  };

  const toggleDone = async () => {
    try {
      const updated = await api.patch<List>(`/lists/${list.id}`, { is_done: !list.is_done });
      setView((current) => ({ ...current, lists: current.lists.map((item) => (item.id === list.id ? { ...item, is_done: updated.is_done } : item)) }));
      await reload(); // what cards block depends on it
    } catch (e) {
      showError(errorMessage(e));
    }
  };

  const addCard = async (body: { title: string } | { template_id: string }) => {
    const created = await api.post<CardDetail>(`/lists/${list.id}/cards`, body);
    // An automation of the list may have archived the card or sent it elsewhere (and made copies).
    if (!created.archived) setView((current) => ({ ...current, cards: upsertCard(current.cards, toSummary(created)) }));
    if (created.archived || created.list_id !== list.id) await reload();
  };

  return (
    <Draggable draggableId={list.id} index={index} isDragDisabled={!canEdit}>
      {(listProvided, listSnapshot) => (
        <div ref={listProvided.innerRef} {...listProvided.draggableProps} className="list-slot">
          <section className={`list ${listSnapshot.isDragging ? "dragging" : ""}`} aria-label={list.title}>
            <header className="list-header" {...listProvided.dragHandleProps}>
              <h3 className="list-title">
                <InlineEdit label="list title" value={list.title} isReadOnly={!canEdit} isMultiline onSave={(title) => void rename(title)} />
              </h3>
              <span className="list-count" title={isFiltering ? `${cards.length} shown` : cards.length === 1 ? "1 card" : `${cards.length} cards`}>
                {cards.length}
              </span>
              {list.is_done && (
                <span className="list-done-mark" title="Done list: cards in it count as done" aria-label="Done list">
                  <Icon name="check" size={16} />
                </span>
              )}
              {hasAutomationMark(list) && (
                <span
                  className={`list-automation-mark ${isAutomationPaused ? "is-paused" : ""}`}
                  title={automationMarkTitle(list)}
                  aria-label={isAutomationPaused ? "Automation, paused" : "Automation"}
                >
                  <Icon name="bolt" size={16} />
                </span>
              )}
              {list.watching && (
                <span className="list-watch-mark" title="You are watching this list" aria-label="Watching">
                  <Icon name="eye" size={16} />
                </span>
              )}
              {(canEdit || canWatch) && (
                <Popover button={<Icon name="more" size={16} />} buttonClassName="icon-button" buttonTitle="List actions" title="List actions" align="right">
                  {(close) => (
                    <div className="menu">
                      {canWatch && (
                        <button
                          className="menu-item"
                          onClick={() => {
                            close();
                            void toggleWatch();
                          }}
                        >
                          <Icon name="eye" /> {list.watching ? "Stop watching" : "Watch"}
                        </button>
                      )}
                      {canEdit && (
                        <>
                          <button
                            className="menu-item"
                            onClick={() => {
                              close();
                              void toggleDone();
                            }}
                          >
                            <Icon name="check" /> {list.is_done ? "Remove Done list mark" : "Mark as Done list"}
                          </button>
                          <button
                            className="menu-item"
                            onClick={() => {
                              close();
                              setIsAutomationOpen(true);
                            }}
                          >
                            <Icon name="bolt" /> Automation…
                          </button>
                          <button
                            className="menu-item"
                            onClick={() => {
                              close();
                              void archive();
                            }}
                          >
                            <Icon name="archive" /> Archive this list
                          </button>
                        </>
                      )}
                    </div>
                  )}
                </Popover>
              )}
            </header>
            <Droppable droppableId={list.id} type="CARD">
              {(provided, snapshot) => (
                <div ref={provided.innerRef} {...provided.droppableProps} className={`list-cards ${snapshot.isDraggingOver ? "drop-target" : ""}`}>
                  {cards.map((card, cardIndex) => (
                    <CardFront key={card.id} card={card} index={cardIndex} />
                  ))}
                  {provided.placeholder}
                </div>
              )}
            </Droppable>
            {canEdit && (
              <footer className="list-footer">
                <Composer openLabel="Add a card" placeholder="Enter a title for this card…" submitLabel="Add card" isMultiline onSubmit={(title) => addCard({ title })} />
                <TemplateCardPicker
                  templates={templateCards}
                  onPick={(template) => addCard({ template_id: template.id }).catch((e) => showError(errorMessage(e)))}
                />
              </footer>
            )}
          </section>
          {isAutomationOpen && <ListAutomationDialog list={list} onClose={() => setIsAutomationOpen(false)} />}
        </div>
      )}
    </Draggable>
  );
}
