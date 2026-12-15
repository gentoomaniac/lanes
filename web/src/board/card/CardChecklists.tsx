import { api } from "../../api";
import { Composer } from "../../components/Composer";
import { InlineEdit } from "../../components/InlineEdit";
import type { CardDetail, Checklist, ChecklistItem } from "../../types";
import { useAttempt, useBoard } from "../BoardContext";
import { useConfirm } from "../../components/Confirm";

interface CardChecklistsProps {
  card: CardDetail;
  setCard: (update: (card: CardDetail) => CardDetail) => void;
}

export function CardChecklists({ card, setCard }: CardChecklistsProps) {
  const { canEdit } = useBoard();
  const attempt = useAttempt();
  const confirm = useConfirm();

  const updateChecklist = (checklistId: string, update: (checklist: Checklist) => Checklist | null) =>
    setCard((current) => ({
      ...current,
      checklists: current.checklists.flatMap((checklist) => (checklist.id === checklistId ? (update(checklist) ?? []) : [checklist])),
    }));


  const toggleItem = (checklist: Checklist, item: ChecklistItem) =>
    attempt(async () => {
      const updated = await api.patch<ChecklistItem>(`/checklist-items/${item.id}`, { done: !item.done });
      updateChecklist(checklist.id, (current) => ({ ...current, items: current.items.map((existing) => (existing.id === item.id ? updated : existing)) }));
    });

  const renameItem = (checklist: Checklist, item: ChecklistItem, text: string) =>
    attempt(async () => {
      const updated = await api.patch<ChecklistItem>(`/checklist-items/${item.id}`, { text });
      updateChecklist(checklist.id, (current) => ({ ...current, items: current.items.map((existing) => (existing.id === item.id ? updated : existing)) }));
    });

  const deleteItem = (checklist: Checklist, item: ChecklistItem) =>
    attempt(async () => {
      await api.delete(`/checklist-items/${item.id}`);
      updateChecklist(checklist.id, (current) => ({ ...current, items: current.items.filter((existing) => existing.id !== item.id) }));
    });

  const renameChecklist = (checklist: Checklist, title: string) =>
    attempt(async () => {
      const updated = await api.patch<Checklist>(`/checklists/${checklist.id}`, { title });
      updateChecklist(checklist.id, () => updated);
    });

  const deleteChecklist = (checklist: Checklist) =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete checklist?",
        message: `The checklist "${checklist.title}" and its items are deleted.`,
        confirmLabel: "Delete checklist",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/checklists/${checklist.id}`);
      updateChecklist(checklist.id, () => null);
    });

  const addItem = async (checklist: Checklist, text: string) => {
    const created = await api.post<ChecklistItem>(`/checklists/${checklist.id}/items`, { text });
    updateChecklist(checklist.id, (current) => ({ ...current, items: [...current.items, created] }));
  };

  return (
    <>
      {card.checklists.map((checklist) => {
        const doneCount = checklist.items.filter((item) => item.done).length;
        const percent = checklist.items.length ? Math.round((doneCount / checklist.items.length) * 100) : 0;
        return (
          <section key={checklist.id} className="checklist">
            <div className="checklist-header">
              <h3>
                <InlineEdit label="checklist title" value={checklist.title} isReadOnly={!canEdit} onSave={(title) => void renameChecklist(checklist, title)} />
              </h3>
              {canEdit && (
                <button className="button" onClick={() => void deleteChecklist(checklist)}>
                  Delete
                </button>
              )}
            </div>
            <div className="progress-row">
              <span className="progress-percent">{percent}%</span>
              <div className="progress" role="progressbar" aria-valuenow={percent} aria-valuemin={0} aria-valuemax={100}>
                <div className={`progress-bar ${percent === 100 ? "complete" : ""}`} style={{ width: `${percent}%` }} />
              </div>
            </div>
            <ul className="checklist-items">
              {checklist.items.map((item) => (
                <li key={item.id} className={`checklist-item ${item.done ? "done" : ""}`}>
                  <input type="checkbox" aria-label={item.text} checked={item.done} disabled={!canEdit} onChange={() => void toggleItem(checklist, item)} />
                  <InlineEdit label="item" value={item.text} isReadOnly={!canEdit} isMultiline onSave={(text) => void renameItem(checklist, item, text)} />
                  {canEdit && (
                    <button className="icon-button" aria-label="Delete item" onClick={() => void deleteItem(checklist, item)}>
                      ✕
                    </button>
                  )}
                </li>
              ))}
            </ul>
            {canEdit && <Composer openLabel="Add an item" placeholder="Add an item" submitLabel="Add" onSubmit={(text) => addItem(checklist, text)} />}
          </section>
        );
      })}
    </>
  );
}
