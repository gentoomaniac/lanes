import { Icon } from "../components/Icon";
import { Popover } from "../components/Popover";
import { EmojiPicker } from "../reactions/EmojiPicker";
import type { AutomationAction, AutomationRule, List } from "../types";
import { useBoard } from "./BoardContext";
import { ACTION_KINDS, emptyAction, isComplete } from "./listAutomationRequest";
import { authorsLine, automationOwnerOf, pausedLine } from "./automationAuthors";

interface AutomationRuleEditorProps {
  /** The number of the rule in the list, so that the pickers of different rules have different names. */
  number: number;
  /** The rule as the server has it; missing for a rule that was not saved yet. */
  saved?: AutomationRule;
  actions: AutomationAction[];
  onChange: (actions: AutomationAction[]) => void;
  /** The lists a move or copy may go to. */
  lists: List[];
  maxActions: number;
  myUserId: string;
  isBusy: boolean;
  onSave: () => void;
  onRemove: () => void;
  /** Moving up or down the order of the rules; missing where the rule cannot go. */
  onMoveUp?: () => void;
  onMoveDown?: () => void;
}

/** One rule of the dialog: who set it up, its actions in order, and its own Save and Remove. */
export function AutomationRuleEditor({ number, saved, actions, onChange, lists, maxActions, myUserId, isBusy, onSave, onRemove, onMoveUp, onMoveDown }: AutomationRuleEditorProps) {
  const { view } = useBoard();
  const authors = saved && authorsLine(saved.created_by, saved.updated_by, automationOwnerOf(view), new Set(view.members.map((member) => member.user_id)));
  const change = (index: number, changed: AutomationAction) => onChange(actions.map((action, i) => (i === index ? changed : action)));
  const swap = (index: number, other: number) => onChange(actions.map((action, i) => (i === index ? actions[other] : i === other ? actions[index] : action)));
  const archiveIndex = actions.findIndex((action) => action.kind === "archive");
  const isArchiveBeforeEnd = archiveIndex >= 0 && archiveIndex < actions.length - 1;
  const isFull = actions.length >= maxActions;

  return (
    <section className="automation-rule" aria-label={`Rule ${number}`}>
      <div className="automation-rule-header">
        <h3>Rule {number}</h3>
        {authors && <span className="hint">{authors}</span>}
        <span className="automation-row-buttons">
          <button className="icon-button" disabled={!onMoveUp || isBusy} onClick={onMoveUp} aria-label={`Move rule ${number} up`} title="Run earlier">
            <Icon name="up" size={14} />
          </button>
          <button className="icon-button" disabled={!onMoveDown || isBusy} onClick={onMoveDown} aria-label={`Move rule ${number} down`} title="Run later">
            <Icon name="down" size={14} />
          </button>
        </span>
      </div>
      {saved && pausedLine("rule", saved, saved.updated_by) && (
        <p className="form-error" role="status">
          {pausedLine("rule", saved, saved.updated_by)}
        </p>
      )}
      {actions.length === 0 && <p className="hint">No actions yet. They run from top to bottom.</p>}
      <ol className="automation-actions">
        {actions.map((action, index) => (
          <li key={index} className="automation-row">
            <span className="automation-kind">{ACTION_KINDS.find((candidate) => candidate.kind === action.kind)?.title}</span>
            <ActionParameter position={index + 1} action={action} lists={lists} onChange={(changed) => change(index, changed)} myUserId={myUserId} />
            <span className="automation-row-buttons">
              <button className="icon-button" disabled={index === 0} onClick={() => swap(index, index - 1)} aria-label={`Move up, action ${index + 1}`} title="Move up">
                <Icon name="up" size={14} />
              </button>
              <button className="icon-button" disabled={index === actions.length - 1} onClick={() => swap(index, index + 1)} aria-label={`Move down, action ${index + 1}`} title="Move down">
                <Icon name="down" size={14} />
              </button>
              <button className="icon-button" onClick={() => onChange(actions.filter((_, i) => i !== index))} aria-label={`Remove action ${index + 1}`} title="Remove action">
                <Icon name="close" size={14} />
              </button>
            </span>
          </li>
        ))}
      </ol>
      {isFull ? (
        <p className="hint">A rule may have {maxActions} actions at most.</p>
      ) : (
        <Popover button="Add action" buttonClassName="button" title="Add action">
          {(close) => (
            <div className="menu">
              {ACTION_KINDS.map(({ kind, title }) => (
                <button
                  key={kind}
                  className="menu-item"
                  onClick={() => {
                    close();
                    onChange([...actions, emptyAction(kind)]);
                  }}
                >
                  {title}
                </button>
              ))}
            </div>
          )}
        </Popover>
      )}
      {isArchiveBeforeEnd && <p className="hint">The steps after “Archive the card” do not run: list it last.</p>}
      <div className="automation-rule-footer">
        <button className="button danger" disabled={isBusy} onClick={onRemove}>
          Remove rule
        </button>
        <button className="button primary" disabled={isBusy || actions.length === 0 || !actions.every(isComplete)} onClick={onSave}>
          Save rule
        </button>
      </div>
    </section>
  );
}

interface ActionParameterProps {
  /** The number of the action in the rule, so that the pickers of different rows have different names. */
  position: number;
  action: AutomationAction;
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
