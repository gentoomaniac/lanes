import { useEffect, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { useConfirm } from "../components/Confirm";
import { FormError } from "../components/FormError";
import type { List, ListCleanup } from "../types";
import { useAction } from "../useAction";
import { useBoard } from "./BoardContext";
import { authorsLine, automationOwnerOf, pausedLine } from "./automationAuthors";
import {
  cleanupDaysOf,
  cleanupFlags,
  cleanupPreviewPath,
  cleanupRequest,
  cleanupSignature,
  DEFAULT_CLEANUP_DAYS,
  MAX_CLEANUP_DAYS,
  MIN_CLEANUP_DAYS,
  previewText,
  isSaveConfirmed,
} from "./listCleanup";

/** How long the field rests before the count of cards is asked for. */
const PREVIEW_DELAY_MS = 300;

/** The clean-up of a list: archive the cards that have been in it for N days, see "List automation" in docs/design.md. */
export function ListCleanupSection({ list }: { list: List }) {
  const { view, setView, subscribe } = useBoard();
  const confirm = useConfirm();
  const { run, error, isBusy } = useAction();
  const path = `/lists/${list.id}/cleanup`;
  /** The saved clean-up as the server had it; undefined while it loads. */
  const [cleanup, setCleanup] = useState<ListCleanup | null | undefined>(undefined);
  const [daysText, setDaysText] = useState(String(DEFAULT_CLEANUP_DAYS));
  const [previewCount, setPreviewCount] = useState<number | undefined>(undefined);
  const [loadError, setLoadError] = useState("");
  const [isChangedByOthers, setIsChangedByOthers] = useState(false);
  const knownSignature = useRef("");

  /** Takes the clean-up as the server has it after a change of our own (see commitRules in ListAutomationDialog). */
  const commit = (next: ListCleanup | null) => {
    knownSignature.current = cleanupSignature(next);
    setCleanup(next);
  };

  // Loads once when the dialog opens; a later change by somebody else only shows a hint.
  useEffect(() => {
    api.get<{ cleanup: ListCleanup | null }>(path).then(
      ({ cleanup: loaded }) => {
        knownSignature.current = cleanupSignature(loaded);
        setCleanup(loaded);
        if (loaded) setDaysText(String(loaded.days));
      },
      (e) => setLoadError(errorMessage(e)),
    );
  }, [path]);

  useEffect(
    () =>
      subscribe((event) => {
        if (event.type !== "resync" && !(event.type === "list.updated" && event.list_id === list.id)) return;
        api.get<{ cleanup: ListCleanup | null }>(path).then(
          ({ cleanup: current }) => {
            if (cleanupSignature(current) !== knownSignature.current) setIsChangedByOthers(true);
          },
          () => {},
        );
      }),
    [subscribe, list.id, path],
  );

  // The board view's flags of the list follow what is saved, for the bolt in the list header.
  useEffect(() => {
    if (cleanup === undefined) return;
    const flags = cleanupFlags(cleanup);
    setView((current) => {
      const shown = current.lists.find((item) => item.id === list.id);
      if (!shown || ((shown.cleanup_days ?? null) === flags.cleanup_days && Boolean(shown.cleanup_paused) === flags.cleanup_paused)) return current;
      return { ...current, lists: current.lists.map((item) => (item.id === list.id ? { ...item, ...flags } : item)) };
    });
  }, [cleanup, list.id, setView]);

  const days = cleanupDaysOf(daysText);
  useEffect(() => {
    if (days === null) return;
    setPreviewCount(undefined); // the count of other days is no answer for these
    let isCurrent = true;
    const timer = setTimeout(() => {
      api.get<{ count: number }>(cleanupPreviewPath(list.id, days)).then(
        ({ count }) => isCurrent && setPreviewCount(count),
        () => isCurrent && setPreviewCount(undefined),
      );
    }, PREVIEW_DELAY_MS);
    return () => {
      isCurrent = false;
      clearTimeout(timer);
    };
  }, [list.id, days]);

  const save = () =>
    run(async () => {
      if (days === null) return;
      // A short period on a full list archives at once; the person is asked before that.
      const fetchCount = async () => (await api.get<{ count: number }>(cleanupPreviewPath(list.id, days))).count;
      if (!(await isSaveConfirmed(fetchCount, days, confirm))) return;
      const saved = await api.put<{ cleanup: ListCleanup }>(path, cleanupRequest(days));
      commit(saved.cleanup);
    });

  const remove = async () => {
    const isConfirmed = await confirm({
      title: "Remove clean-up?",
      message: `Cards will stay in “${list.title}” as long as they are not archived by hand.`,
      confirmLabel: "Remove clean-up",
      danger: true,
    });
    if (!isConfirmed) return;
    await run(async () => {
      await api.delete(path);
      commit(null);
    });
  };

  return (
    <section className="automation-cleanup" aria-label="Clean-up">
      <div className="automation-rule-header">
        <h3>Clean-up</h3>
        {cleanup && (
          <span className="hint">
            {authorsLine(cleanup.created_by, cleanup.updated_by, automationOwnerOf(view), new Set(view.members.map((member) => member.user_id)))}
          </span>
        )}
      </div>
      {loadError && <FormError message={loadError} role="alert" />}
      {isChangedByOthers && (
        <p className="hint" role="status">
          The clean-up of this list was changed by someone else. Close the dialog and open it again to see it; saving here replaces it with what is shown.
        </p>
      )}
      {cleanup && pausedLine("clean-up", cleanup, cleanup.updated_by) && (
        <p className="form-error" role="status">
          {pausedLine("clean-up", cleanup, cleanup.updated_by)}
        </p>
      )}
      {cleanup !== undefined && (
        <>
          <label className="automation-days">
            Archive cards that have been in this list for
            <input
              type="number"
              min={MIN_CLEANUP_DAYS}
              max={MAX_CLEANUP_DAYS}
              value={daysText}
              aria-label="Days until cards are archived"
              onChange={(e) => setDaysText(e.target.value)}
            />
            days
          </label>
          {days === null ? (
            <p className="hint">Enter a whole number of days from {MIN_CLEANUP_DAYS} to {MAX_CLEANUP_DAYS}.</p>
          ) : (
            previewCount !== undefined && (
              <p className="hint cleanup-preview" role="status">
                {previewText(previewCount)}
              </p>
            )
          )}
          <p className="hint">Cards that were restored before this feature was added may count from an earlier date.</p>
          <div className="automation-rule-footer">
            <button className="button danger" disabled={isBusy || !cleanup} onClick={() => void remove()}>
              Remove clean-up
            </button>
            <button className="button primary" disabled={isBusy || days === null} onClick={() => void save()}>
              Save clean-up
            </button>
          </div>
        </>
      )}
      <FormError message={error} role="alert" />
    </section>
  );
}
