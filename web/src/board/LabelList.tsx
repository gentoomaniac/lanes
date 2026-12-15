import { useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import type { Label } from "../types";
import { useBoard } from "./BoardContext";
import { colorValue, PALETTE } from "./colors";
import { useConfirm } from "../components/Confirm";

interface LabelListProps {
  /** With these two, every label gets a checkbox (the card's label picker). */
  selectedIds?: string[];
  onToggle?: (label: Label, shouldSelect: boolean) => void;
}

/** The board's labels with create, edit and delete. */
export function LabelList({ selectedIds, onToggle }: LabelListProps) {
  const { view, canEdit, setView } = useBoard();
  /** The label being edited, "new" for the create form, null for none. */
  const [editing, setEditing] = useState<Label | "new" | null>(null);

  return (
    <div className="label-list">
      {editing ? (
        <LabelForm
          label={editing === "new" ? null : editing}
          onDone={(saved) => {
            if (saved) {
              setView((current) => ({
                ...current,
                labels: current.labels.some((label) => label.id === saved.id) ? current.labels.map((label) => (label.id === saved.id ? saved : label)) : [...current.labels, saved],
              }));
            }
            setEditing(null);
          }}
          onDeleted={(deleted) => {
            setView((current) => ({
              ...current,
              labels: current.labels.filter((label) => label.id !== deleted.id),
              cards: current.cards.map((card) => ({ ...card, label_ids: card.label_ids.filter((id) => id !== deleted.id) })),
            }));
            setEditing(null);
          }}
        />
      ) : (
        <>
          {view.labels.map((label) => (
            <div key={label.id} className="label-row">
              {onToggle && selectedIds && (
                <input type="checkbox" aria-label={`Label ${label.name || label.color}`} checked={selectedIds.includes(label.id)} disabled={!canEdit} onChange={(e) => onToggle(label, e.target.checked)} />
              )}
              <span className="label-swatch" style={{ background: colorValue(label.color) }}>
                {label.name}
              </span>
              {canEdit && (
                <button className="icon-button" aria-label="Edit label" onClick={() => setEditing(label)}>
                  ✎
                </button>
              )}
            </div>
          ))}
          {canEdit && (
            <button className="button wide" onClick={() => setEditing("new")}>
              Create a new label
            </button>
          )}
        </>
      )}
    </div>
  );
}

interface LabelFormProps {
  label: Label | null;
  onDone: (saved: Label | null) => void;
  onDeleted: (label: Label) => void;
}

function LabelForm({ label, onDone, onDeleted }: LabelFormProps) {
  const { view, showError } = useBoard();
  const confirm = useConfirm();
  const [name, setName] = useState(label?.name ?? "");
  const [color, setColor] = useState(label?.color ?? "green");

  const save = async (event: FormEvent) => {
    event.preventDefault();
    try {
      const body = { name: name.trim(), color };
      onDone(label ? await api.patch<Label>(`/labels/${label.id}`, body) : await api.post<Label>(`/boards/${view.board.id}/labels`, body));
    } catch (e) {
      showError(errorMessage(e));
    }
  };

  const remove = async () => {
    if (!label) return;
    const confirmed = await confirm({ title: "Delete label?", message: "The label is removed from the board and all its cards.", confirmLabel: "Delete label", danger: true });
    if (!confirmed) return;
    try {
      await api.delete(`/labels/${label.id}`);
      onDeleted(label);
    } catch (e) {
      showError(errorMessage(e));
    }
  };

  return (
    <form className="stack" onSubmit={save}>
      <span className="label-swatch preview" style={{ background: colorValue(color) }}>
        {name}
      </span>
      <input placeholder="Label name (optional)" aria-label="Label name" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
      <div className="swatches">
        {Object.keys(PALETTE).map((colorName) => (
          <button key={colorName} type="button" className={`swatch ${colorName === color ? "selected" : ""}`} style={{ background: PALETTE[colorName] }} aria-label={colorName} onClick={() => setColor(colorName)} />
        ))}
      </div>
      <div className="row">
        <button className="button primary">{label ? "Save" : "Create"}</button>
        <button type="button" className="button" onClick={() => onDone(null)}>
          Cancel
        </button>
        <span className="spacer" />
        {label && (
          <button type="button" className="button danger" onClick={() => void remove()}>
            Delete
          </button>
        )}
      </div>
    </form>
  );
}
