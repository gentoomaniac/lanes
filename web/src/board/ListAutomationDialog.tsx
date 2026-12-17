import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { useConfirm } from "../components/Confirm";
import { Dialog, DialogHeader } from "../components/Dialog";
import { FormError } from "../components/FormError";
import { Icon } from "../components/Icon";
import { Popover } from "../components/Popover";
import { ApiError } from "../httpResult";
import { EmojiPicker } from "../reactions/EmojiPicker";
import { useSession } from "../session";
import type { AutomationAction, List, ListAutomation } from "../types";
import { useAction } from "../useAction";
import { useBoard } from "./BoardContext";
import { ACTION_KINDS, automationRequest, emptyAction, isComplete } from "./listAutomationRequest";
import "./automation.css";

/** Sets what happens when a card is added to the list, see "List automation" in docs/design.md. */
export function ListAutomationDialog({ list, onClose }: { list: List; onClose: () => void }) {
  const { view, setView } = useBoard();
  const { user } = useSession();
  const confirm = useConfirm();
  const { run, error, isBusy } = useAction();
  /** The saved rule: undefined while it loads, null when the list has none. */
  const [saved, setSaved] = useState<ListAutomation | null | undefined>(undefined);
  const [actions, setActions] = useState<AutomationAction[]>([]);
  const [loadError, setLoadError] = useState("");

  const [hasRuleAtOpen] = useState(list.has_automation);
  // Loads once when the dialog opens: a later change of the flag (a live update) must not drop
  // the user's edits, so it only shows a hint.
  useEffect(() => {
    // The view says whether there is a rule; a stale view may still be wrong, hence the 404 below.
    if (!hasRuleAtOpen) {
      setSaved(null);
      return;
    }
    api.get<ListAutomation>(`/lists/${list.id}/automation`).then(
      (rule) => {
        setSaved(rule);
        setActions(rule.actions);
      },
      (e) => (e instanceof ApiError && e.status === 404 ? setSaved(null) : setLoadError(errorMessage(e))),
    );
  }, [list.id, hasRuleAtOpen]);

  const isChangedByOthers = saved !== undefined && list.has_automation !== (saved !== null);

  const setFlags = (hasAutomation: boolean) =>
    setView((current) => ({ ...current, lists: current.lists.map((item) => (item.id === list.id ? { ...item, has_automation: hasAutomation, automation_paused: false } : item)) }));

  const save = () =>
    run(async () => {
      await api.put<ListAutomation>(`/lists/${list.id}/automation`, automationRequest(actions));
      setFlags(true);
      onClose();
    });

  const remove = async () => {
    const isConfirmed = await confirm({
      title: "Remove automation?",
      message: `Cards added to “${list.title}” will not be changed any more.`,
      confirmLabel: "Remove automation",
      danger: true,
    });
    if (!isConfirmed) return;
    await run(async () => {
      await api.delete(`/lists/${list.id}/automation`);
      setFlags(false);
      onClose();
    });
  };

  const change = (index: number, changed: AutomationAction) => setActions((current) => current.map((action, i) => (i === index ? changed : action)));
  const swap = (index: number, other: number) =>
    setActions((current) => current.map((action, i) => (i === index ? current[other] : i === other ? current[index] : action)));

  const otherLists = view.lists.filter((candidate) => candidate.id !== list.id && !candidate.archived);
  const archiveIndex = actions.findIndex((action) => action.kind === "archive");
  const isArchiveBeforeEnd = archiveIndex >= 0 && archiveIndex < actions.length - 1;
  const title = `When a card is added to “${list.title}”`;

  return (
    <Dialog title={title} onClose={onClose} className="automation-dialog">
      <DialogHeader title={title} onClose={onClose} />
      <div className="dialog-body stack">
        {saved === undefined && !loadError && <p className="hint">Loading…</p>}
        <FormError message={loadError} role="alert" />
        {isChangedByOthers && (
          <p className="hint" role="status">
            This list's automation was changed by someone else. Saving replaces it with what is shown here.
          </p>
        )}
        {saved && <p className="hint">Set up by {saved.set_by.name}.</p>}
        {saved?.paused && (
          <p className="form-error" role="status">
            {saved.set_by.name} {saved.paused_reason === "inactive" ? "is deactivated" : "can no longer edit this board"}, so this does not run. Saving makes it run as you.
          </p>
        )}
        {saved !== undefined && (
          <>
            {actions.length === 0 && <p className="hint">No actions yet. They run from top to bottom.</p>}
            <ol className="automation-actions">
              {actions.map((action, index) => (
                <li key={index} className="automation-row">
                  <span className="automation-kind">{ACTION_KINDS.find((candidate) => candidate.kind === action.kind)?.title}</span>
                  <ActionParameter position={index + 1} action={action} lists={otherLists} onChange={(changed) => change(index, changed)} myUserId={user?.id ?? ""} />
                  <span className="automation-row-buttons">
                    <button className="icon-button" disabled={index === 0} onClick={() => swap(index, index - 1)} aria-label={`Move up, action ${index + 1}`} title="Move up">
                      <Icon name="up" size={14} />
                    </button>
                    <button className="icon-button" disabled={index === actions.length - 1} onClick={() => swap(index, index + 1)} aria-label={`Move down, action ${index + 1}`} title="Move down">
                      <Icon name="down" size={14} />
                    </button>
                    <button className="icon-button" onClick={() => setActions((current) => current.filter((_, i) => i !== index))} aria-label={`Remove action ${index + 1}`} title="Remove action">
                      <Icon name="close" size={14} />
                    </button>
                  </span>
                </li>
              ))}
            </ol>
            <Popover button="Add action" buttonClassName="button" title="Add action">
              {(close) => (
                <div className="menu">
                  {ACTION_KINDS.map(({ kind, title: kindTitle }) => (
                    <button
                      key={kind}
                      className="menu-item"
                      onClick={() => {
                        close();
                        setActions((current) => [...current, emptyAction(kind)]);
                      }}
                    >
                      {kindTitle}
                    </button>
                  ))}
                </div>
              )}
            </Popover>
            {isArchiveBeforeEnd && <p className="hint">The steps after “Archive the card” do not run: list it last.</p>}
            <p className="hint">Cards that this automation moves or copies do not trigger the automation of their list, and neither does moving a card within its list or restoring it from the archive.</p>
          </>
        )}
        <FormError message={error} role="alert" />
        <div className="dialog-footer">
          {saved && (
            <button className="button danger automation-remove" disabled={isBusy} onClick={() => void remove()}>
              Remove automation
            </button>
          )}
          <button className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary" disabled={isBusy || saved === undefined || actions.length === 0 || !actions.every(isComplete)} onClick={() => void save()}>
            Save
          </button>
        </div>
      </div>
    </Dialog>
  );
}

interface ActionParameterProps {
  /** The number of the action in the list, so that the pickers of different rows have different names. */
  position: number;
  action: AutomationAction;
  /** The lists a move or copy may go to. */
  lists: List[];
  onChange: (action: AutomationAction) => void;
  myUserId: string;
}

/** The picker of the one field an action's kind takes. */
function ActionParameter({ position, action, lists, onChange, myUserId }: ActionParameterProps) {
  const { view } = useBoard();
  switch (action.kind) {
    case "move":
    case "copy":
      return (
        <>
          <select aria-label={`List, action ${position}`} value={action.list_id ?? ""} onChange={(e) => onChange({ ...action, list_id: e.target.value })}>
            <option value="">Choose a list…</option>
            {lists.map((candidate) => (
              <option key={candidate.id} value={candidate.id}>
                {candidate.title}
              </option>
            ))}
          </select>
          <select
            aria-label={`Placement, action ${position}`}
            value={action.placement ?? "bottom"}
            onChange={(e) => onChange({ ...action, placement: e.target.value as "top" | "bottom" })}
          >
            <option value="bottom">At the bottom</option>
            <option value="top">At the top</option>
          </select>
        </>
      );
    case "add_label":
    case "remove_label":
      return (
        <select aria-label={`Label, action ${position}`} value={action.label_id ?? ""} onChange={(e) => onChange({ ...action, label_id: e.target.value })}>
          <option value="">Choose a label…</option>
          {view.labels.map((label) => (
            <option key={label.id} value={label.id}>
              {label.name || label.color}
            </option>
          ))}
        </select>
      );
    case "add_member":
      return (
        <>
          <select aria-label={`Member, action ${position}`} value={action.user_id ?? ""} onChange={(e) => onChange({ ...action, user_id: e.target.value })}>
            <option value="">Choose a member…</option>
            {view.members.map((member) => (
              <option key={member.user_id} value={member.user_id}>
                {member.name}
              </option>
            ))}
          </select>
          <button className="button" onClick={() => onChange({ ...action, user_id: myUserId })} disabled={!view.members.some((member) => member.user_id === myUserId)}>
            Join
          </button>
        </>
      );
    case "set_due":
      return (
        <label className="automation-days">
          <input
            type="number"
            min={0}
            max={365}
            aria-label="Days from now"
            value={action.days ?? ""}
            onChange={(e) => onChange({ ...action, days: e.target.value === "" ? undefined : Number(e.target.value) })}
          />
          days from now
        </label>
      );
    case "set_marker":
      return (
        <Popover button={action.marker || "Choose…"} buttonClassName="button" title="Marker">
          {(close) => (
            <EmojiPicker
              onPick={(emoji) => {
                close();
                onChange({ ...action, marker: emoji });
              }}
            />
          )}
        </Popover>
      );
    default:
      return null;
  }
}
