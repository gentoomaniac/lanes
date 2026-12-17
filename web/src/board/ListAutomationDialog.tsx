import { useEffect, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { useConfirm } from "../components/Confirm";
import { Dialog, DialogHeader } from "../components/Dialog";
import { FormError } from "../components/FormError";
import { ApiError } from "../httpResult";
import { useSession } from "../session";
import type { AutomationAction, AutomationRule, List, ListAutomations } from "../types";
import { useAction } from "../useAction";
import { AutomationRuleEditor } from "./AutomationRuleEditor";
import { useBoard } from "./BoardContext";
import { ListCleanupSection } from "./ListCleanupSection";
import { automationOrderRequest, automationRequest, rulesSignature } from "./listAutomationRequest";
import "./automation.css";

/** A rule that is not saved yet; the key keeps its editor's state when its first save gives it an id. */
interface NewRule {
  key: string;
  actions: AutomationAction[];
}

/** Sets what happens when a card is added to the list, and the clean-up of its old cards; see "List automation" in docs/design.md. */
export function ListAutomationDialog({ list, onClose }: { list: List; onClose: () => void }) {
  const { view, setView, subscribe } = useBoard();
  const { user } = useSession();
  const confirm = useConfirm();
  const { run, error, isBusy } = useAction();
  /** The saved rules as the server had them, in the order they run; undefined while they load. */
  const [rules, setRules] = useState<AutomationRule[] | undefined>(undefined);
  const [limits, setLimits] = useState<ListAutomations["limits"] | undefined>(undefined);
  /** The unsaved edits of the saved rules, by rule id. */
  const [edits, setEdits] = useState<Record<string, AutomationAction[]>>({});
  const [newRules, setNewRules] = useState<NewRule[]>([]);
  const [loadError, setLoadError] = useState("");
  const [isChangedByOthers, setIsChangedByOthers] = useState(false);
  const knownSignature = useRef("");
  const newRuleCount = useRef(0);

  const rulesPath = `/lists/${list.id}/automations`;

  /**
   * Takes the rules as the server has them after a change of our own. The signature is set at once,
   * not after the next render: the answer to a refetch for a live update may arrive in between and
   * must not look like somebody else's change.
   */
  const commitRules = (next: AutomationRule[]) => {
    knownSignature.current = rulesSignature(next);
    setRules(next);
  };

  // Loads once when the dialog opens: a later change by somebody else (a live update) must not
  // drop the user's edits, so it only shows a hint.
  useEffect(() => {
    api.get<ListAutomations>(rulesPath).then(
      (loaded) => {
        knownSignature.current = rulesSignature(loaded.rules);
        setRules(loaded.rules);
        setLimits(loaded.limits);
      },
      (e) => setLoadError(errorMessage(e)),
    );
  }, [rulesPath]);

  useEffect(
    () =>
      subscribe((event) => {
        if (event.type !== "resync" && !(event.type === "list.updated" && event.list_id === list.id)) return;
        api.get<ListAutomations>(rulesPath).then(
          (current) => {
            if (rulesSignature(current.rules) !== knownSignature.current) setIsChangedByOthers(true);
            setLimits(current.limits);
          },
          () => {},
        );
      }),
    [subscribe, list.id, rulesPath],
  );

  // The saved rules are what the board view's flags for the list say; the view learns of our own
  // changes here, and of other people's by its own live updates.
  useEffect(() => {
    if (!rules) return;
    const hasAutomation = rules.length > 0;
    const isPaused = rules.some((rule) => rule.paused);
    setView((current) => {
      const shown = current.lists.find((item) => item.id === list.id);
      if (!shown || (Boolean(shown.has_automation) === hasAutomation && Boolean(shown.automation_paused) === isPaused)) return current;
      return { ...current, lists: current.lists.map((item) => (item.id === list.id ? { ...item, has_automation: hasAutomation, automation_paused: isPaused } : item)) };
    });
  }, [rules, list.id, setView]);

  const dropEdits = (ruleId: string) =>
    setEdits((current) => Object.fromEntries(Object.entries(current).filter(([id]) => id !== ruleId)));

  const saveRule = (rule: AutomationRule) =>
    run(async () => {
      let saved: AutomationRule;
      try {
        saved = await api.put<AutomationRule>(`/automations/${rule.id}`, automationRequest(edits[rule.id] ?? rule.actions));
      } catch (e) {
        // Somebody else removed it meanwhile: it is gone here too, and the error says so.
        if (e instanceof ApiError && e.status === 404) {
          commitRules((rules ?? []).filter((item) => item.id !== rule.id));
          dropEdits(rule.id);
        }
        throw e;
      }
      commitRules((rules ?? []).map((item) => (item.id === rule.id ? saved : item)));
      dropEdits(rule.id);
    });

  const saveNewRule = (newRule: NewRule) =>
    run(async () => {
      const saved = await api.post<AutomationRule>(rulesPath, automationRequest(newRule.actions));
      commitRules([...(rules ?? []), saved]);
      setNewRules((current) => current.filter((item) => item.key !== newRule.key));
    });

  const removeRule = async (rule: AutomationRule) => {
    const isConfirmed = await confirm({
      title: "Remove rule?",
      message: `Cards added to “${list.title}” will not be changed by this rule any more.`,
      confirmLabel: "Remove rule",
      danger: true,
    });
    if (!isConfirmed) return;
    await run(async () => {
      try {
        await api.delete(`/automations/${rule.id}`);
      } catch (e) {
        // Somebody else removed it first: it is gone, as it should be.
        if (!(e instanceof ApiError && e.status === 404)) throw e;
      }
      commitRules((rules ?? []).filter((item) => item.id !== rule.id));
      dropEdits(rule.id);
    });
  };

  const moveRule = (index: number, offset: number) =>
    run(async () => {
      const reordered = [...(rules ?? [])];
      reordered.splice(index + offset, 0, ...reordered.splice(index, 1));
      await api.put(`${rulesPath}/order`, automationOrderRequest(reordered.map((rule) => rule.id)));
      commitRules(reordered);
    });

  const addRule = () => {
    newRuleCount.current += 1;
    setNewRules((current) => [...current, { key: `new-${newRuleCount.current}`, actions: [] }]);
  };

  const otherLists = view.lists.filter((candidate) => candidate.id !== list.id && !candidate.archived);
  const ruleCount = (rules?.length ?? 0) + newRules.length;
  const isRuleLimitReached = limits !== undefined && ruleCount >= limits.rules;
  const title = `Automation of “${list.title}”`;
  const common = { lists: otherLists, maxActions: limits?.actions_per_rule ?? 0, myUserId: user?.id ?? "", isBusy };

  return (
    <Dialog title={title} onClose={onClose} className="automation-dialog">
      <DialogHeader title={title} onClose={onClose} />
      <div className="dialog-body stack">
        {rules === undefined && !loadError && <p className="hint">Loading…</p>}
        <FormError message={loadError} role="alert" />
        {isChangedByOthers && (
          <p className="hint" role="status">
            The rules of this list were changed by someone else. Close the dialog and open it again to see them; saving a rule here replaces that rule with what is shown.
          </p>
        )}
        {rules !== undefined && (
          <>
            <h3 className="automation-heading">When a card is added to this list</h3>
            {ruleCount === 0 && <p className="hint">No rules yet.</p>}
            {ruleCount > 1 && <p className="hint">The rules run from top to bottom. A rule that moves or archives the card ends the run: the rules after it do not run.</p>}
            {rules.map((rule, index) => (
              <AutomationRuleEditor
                key={rule.id}
                number={index + 1}
                saved={rule}
                actions={edits[rule.id] ?? rule.actions}
                onChange={(actions) => setEdits((current) => ({ ...current, [rule.id]: actions }))}
                onSave={() => void saveRule(rule)}
                onRemove={() => void removeRule(rule)}
                onMoveUp={index > 0 ? () => void moveRule(index, -1) : undefined}
                onMoveDown={index < rules.length - 1 ? () => void moveRule(index, 1) : undefined}
                {...common}
              />
            ))}
            {newRules.map((newRule, index) => (
              <AutomationRuleEditor
                key={newRule.key}
                number={rules.length + index + 1}
                actions={newRule.actions}
                onChange={(actions) => setNewRules((current) => current.map((item) => (item.key === newRule.key ? { ...item, actions } : item)))}
                onSave={() => void saveNewRule(newRule)}
                onRemove={() => setNewRules((current) => current.filter((item) => item.key !== newRule.key))}
                {...common}
              />
            ))}
            <div>
              <button className="button" disabled={isBusy || isRuleLimitReached} onClick={addRule}>
                Add rule
              </button>
              {limits && isRuleLimitReached && <span className="hint"> A list may have {limits.rules} {limits.rules === 1 ? "rule" : "rules"}; an instance admin can allow more.</span>}
            </div>
            <p className="hint">Cards that a rule moves or copies do not trigger the rules of their list, and neither does moving a card within its list or restoring it from the archive.</p>
          </>
        )}
        <ListCleanupSection list={list} />
        <FormError message={error} role="alert" />
        <div className="dialog-footer">
          <button className="button" onClick={onClose}>
            Close
          </button>
        </div>
      </div>
    </Dialog>
  );
}
