import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import type { LinkType } from "../types";
import { FormError } from "./FormError";
import { InlineEdit } from "./InlineEdit";
import "./link-type-editor.css";
import { useConfirm } from "./Confirm";

interface LinkTypeEditorProps {
  /** The board whose own types are edited, or null for the global types (instance admins). */
  boardId: string | null;
}

/** Lists, renames, adds and deletes link types: the global ones, or those of one board. */
export function LinkTypeEditor({ boardId }: LinkTypeEditorProps) {
  const [allTypes, setAllTypes] = useState<LinkType[] | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    const types = await api.get<LinkType[]>(boardId ? `/link-types?board_id=${boardId}` : "/link-types");
    setAllTypes(types);
  }, [boardId]);
  useEffect(() => {
    load().catch((e) => setError(errorMessage(e)));
  }, [load]);

  /** Runs a change, then reloads; a refusal (e.g. 409) is shown instead of thrown. */
  const change = async (action: () => Promise<unknown>) => {
    try {
      setError("");
      await action();
      await load();
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  if (!allTypes) return <p className="hint">{error || "Loading…"}</p>;
  const types = allTypes.filter((type) => type.board_id === boardId);

  return (
    <div className="link-type-editor">
      <FormError message={error} role="alert" />
      {types.length === 0 && <p className="hint">No link types here yet.</p>}
      <ul className="link-type-list">
        {types.map((type) => (
          <LinkTypeRow key={type.id} type={type} allTypes={allTypes} change={change} />
        ))}
      </ul>
      <AddLinkType boardId={boardId} change={change} />
    </div>
  );
}

type Change = (action: () => Promise<unknown>) => Promise<void>;

function LinkTypeRow({ type, allTypes, change }: { type: LinkType; allTypes: LinkType[]; change: Change }) {
  const [isDeleting, setIsDeleting] = useState(false);
  const [moveTo, setMoveTo] = useState("");
  const confirm = useConfirm();
  const patch = (fields: Partial<LinkType>) => change(() => api.patch(`/link-types/${type.id}`, fields));
  const isInUse = type.link_count > 0;
  // Links can only move to a type with the same flags that is valid for the same cards.
  const targets = allTypes.filter(
    (other) => other.id !== type.id && other.symmetric === type.symmetric && other.blocks_target === type.blocks_target && (other.board_id === null || other.board_id === type.board_id),
  );

  const remove = () =>
    change(async () => {
      if (isInUse) await api.delete(`/link-types/${type.id}?move_to=${moveTo}`);
      else if (await confirm({ title: "Delete link type?", message: `The link type "${type.outward_name}" is deleted.`, confirmLabel: "Delete link type", danger: true })) {
        await api.delete(`/link-types/${type.id}`);
      }
    });

  return (
    <li className="link-type-row">
      <div className="link-type-names">
        <InlineEdit label="outward name" value={type.outward_name} onSave={(outward_name) => void patch({ outward_name })} />
        {!type.symmetric && (
          <>
            <span className="hint">/</span>
            <InlineEdit label="inward name" value={type.inward_name} onSave={(inward_name) => void patch({ inward_name })} />
          </>
        )}
      </div>
      <label className="picker-row" title="One name for both cards, like “relates to”. Fixed once the type is used.">
        <input type="checkbox" checked={type.symmetric} disabled={isInUse || type.blocks_target} onChange={(event) => void patch({ symmetric: event.target.checked })} />
        Same name both ways
      </label>
      <label className="picker-row" title="The card at the outward end has to be done before the inward card can go on. Fixed once the type is used.">
        <input type="checkbox" checked={type.blocks_target} disabled={isInUse || type.symmetric} onChange={(event) => void patch({ blocks_target: event.target.checked })} />
        Blocks
      </label>
      <span className="hint">{type.link_count} {type.link_count === 1 ? "link" : "links"}</span>
      {isDeleting && isInUse ? (
        <div className="link-type-move">
          <select aria-label="Move its links to" value={moveTo} onChange={(event) => setMoveTo(event.target.value)}>
            <option value="">Move its links to…</option>
            {targets.map((target) => (
              <option key={target.id} value={target.id}>
                {target.outward_name} / {target.inward_name}
              </option>
            ))}
          </select>
          <button className="button danger" disabled={!moveTo} onClick={() => void remove()}>
            Move links and delete
          </button>
          <button className="button" onClick={() => setIsDeleting(false)}>
            Cancel
          </button>
        </div>
      ) : (
        <button className="button" onClick={() => (isInUse ? setIsDeleting(true) : void remove())}>
          Delete
        </button>
      )}
    </li>
  );
}

function AddLinkType({ boardId, change }: { boardId: string | null; change: Change }) {
  const [outwardName, setOutwardName] = useState("");
  const [inwardName, setInwardName] = useState("");
  const [isSymmetric, setIsSymmetric] = useState(false);
  const [blocksTarget, setBlocksTarget] = useState(false);

  const add = (event: FormEvent) => {
    event.preventDefault();
    void change(async () => {
      await api.post("/link-types", { board_id: boardId, outward_name: outwardName, inward_name: inwardName, symmetric: isSymmetric, blocks_target: blocksTarget });
      setOutwardName("");
      setInwardName("");
    });
  };

  return (
    <form className="link-type-add" onSubmit={add}>
      <input aria-label="Outward name" placeholder="Name, e.g. blocks" value={outwardName} onChange={(event) => setOutwardName(event.target.value)} required />
      {!isSymmetric && <input aria-label="Inward name" placeholder="Other end, e.g. is blocked by" value={inwardName} onChange={(event) => setInwardName(event.target.value)} required />}
      <label className="picker-row">
        <input type="checkbox" checked={isSymmetric} disabled={blocksTarget} onChange={(event) => setIsSymmetric(event.target.checked)} />
        Same name both ways
      </label>
      <label className="picker-row">
        <input type="checkbox" checked={blocksTarget} disabled={isSymmetric} onChange={(event) => setBlocksTarget(event.target.checked)} />
        Blocks
      </label>
      <button className="button primary">Add link type</button>
    </form>
  );
}
