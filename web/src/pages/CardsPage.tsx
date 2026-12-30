import { useCallback, useEffect, useMemo, useState } from "react";
import { useNavigate, useSearchParams } from "react-router";
import { api, errorMessage } from "../api";
import { useOverviewReload } from "../board/liveUpdates";
import { memberCardPath } from "../board/paths";
import { CardCalendar } from "../cardviews/CardCalendar";
import { CompactTable } from "../cardviews/CompactTable";
import { WorkspaceTable } from "../cardviews/WorkspaceTable";
import { ViewSwitch } from "../cardviews/ViewSwitch";
import { fromWorkspaceCard, type ViewCard, type WorkspaceCardPage, type WorkspaceLabel } from "../cardviews/viewCard";
import { newestRequestGuard } from "../newestRequest";
import { useOnline } from "../online";
import { useSession } from "../session";
import type { Team } from "../types";
import { useLoad } from "../useLoad";
import { CardsFilterMenu } from "./CardsFilterMenu";
import { activeFilterCount, SORT_OPTIONS, useCardsFilters } from "./cardsFilters";
import "../cardviews/cardviews.css";

type WorkspaceView = "table" | "calendar";
interface DueRange {
  from: string;
  to: string;
}

const TITLE_FILTER_DEBOUNCE_MS = 300;

const MAX_SHOWN_NOTE = "Only the first 500 cards are shown; narrow them down with the scope or by showing the cards assigned to you.";

/** The cards of all boards the user is a member of as a table or a calendar. Needs the server, nothing of it is saved for offline reading. */
export function CardsPage() {
  const { isOffline } = useOnline();
  const navigate = useNavigate();
  const { user } = useSession();
  const [params, setParams] = useSearchParams();
  const view: WorkspaceView = params.get("view") === "calendar" ? "calendar" : "table";
  const { filters, sort, query: filterString } = useCardsFilters(params);
  // What the title field shows right now; the URL (and so the request) follows once typing pauses.
  const [titleDraft, setTitleDraft] = useState(filters.title);

  const { data: teams, reload: reloadTeams } = useLoad<Team[]>("/teams", []);
  const { data: labelChoices, reload: reloadLabels } = useLoad<WorkspaceLabel[]>("/me/labels", []);
  const [cards, setCards] = useState<ViewCard[] | null>(null);
  const [isTruncated, setIsTruncated] = useState(false);
  const [range, setRange] = useState<DueRange | null>(null);
  const [error, setError] = useState("");
  const beginRequest = useMemo(newestRequestGuard, []);

  const setParam = (name: string, value: string | null) =>
    setParams(
      (current) => {
        const next = new URLSearchParams(current);
        if (value === null) next.delete(name);
        else next.set(name, value);
        return next;
      },
      { replace: true },
    );

  // The URL can change without the field (back, forward, a link): the field follows.
  useEffect(() => {
    setTitleDraft((draft) => (draft.trim() === filters.title ? draft : filters.title));
  }, [filters.title]);

  useEffect(() => {
    const timer = setTimeout(() => setParam("q", titleDraft.trim() || null), TITLE_FILTER_DEBOUNCE_MS);
    return () => clearTimeout(timer);
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- setParam is new on every render; only a changed draft restarts the timer
  }, [titleDraft]);

  // The calendar asks for the days it shows; it reports them after its first render.
  const isWaitingForRange = view === "calendar" && range === null;
  const load = useCallback(async () => {
    if (isWaitingForRange || isOffline) return;
    const query = new URLSearchParams(filterString);
    if (view === "calendar" && range) {
      query.set("due_from", range.from);
      query.set("due_to", range.to);
    }
    const isNewest = beginRequest();
    try {
      const page = await api.get<WorkspaceCardPage>(`/me/cards?${query}`);
      if (!isNewest()) return;
      setCards(page.cards.map((card) => fromWorkspaceCard(card)));
      setIsTruncated(page.truncated);
      setError("");
    } catch (e) {
      if (isNewest()) setError(errorMessage(e));
    }
  }, [filterString, view, range, isWaitingForRange, isOffline, beginRequest]);
  useEffect(() => {
    void load();
  }, [load]);
  // The reload is the page's own, so a live update keeps the scope, filter and calendar range; the team and label lists follow too.
  useOverviewReload("cards", () => {
    void load();
    void reloadTeams();
    void reloadLabels();
  });

  // Cards loaded before the connection dropped stay readable but cannot be dragged.
  // A card marked done here leaves the list at once when done cards are hidden.
  const shownCards = useMemo(
    () => cards && cards.filter((card) => filters.isShowingDone || !card.isDone).map((card) => ({ ...card, canEdit: card.canEdit && !isOffline })),
    [cards, isOffline, filters.isShowingDone],
  );

  const setLabels = (labels: string[]) =>
    setParams(
      (current) => {
        const next = new URLSearchParams(current);
        next.delete("labels");
        for (const name of labels) next.append("labels", name);
        return next;
      },
      { replace: true },
    );

  const clearFilters = () => {
    setTitleDraft("");
    setParams(
      (current) => {
        const next = new URLSearchParams(current);
        for (const name of ["scope", "assigned", "q", "labels", "done"]) next.delete(name);
        return next;
      },
      { replace: true },
    );
  };
  const isEmptyByFilters = shownCards !== null && shownCards.length === 0 && activeFilterCount(filters) > 0;

  const openCard = (card: ViewCard) => navigate(memberCardPath(card.ref));

  const toggleDone = async (card: ViewCard, isDone: boolean) => {
    const setDone = (value: boolean) =>
      setCards(
        (current) =>
          current &&
          current.map((existing) =>
            existing.id === card.id
              ? {
                  ...existing,
                  dueComplete: value,
                  isDone: value || (card.isDone && !card.dueComplete),
                }
              : existing,
          ),
      );
    setDone(isDone);
    try {
      await api.patch(`/cards/${card.id}`, { due_complete: isDone });
    } catch (e) {
      setDone(card.dueComplete);
      setError(errorMessage(e));
    }
  };

  const moveDue = async (card: ViewCard, dueAt: string) => {
    setCards((current) => current && current.map((existing) => (existing.id === card.id ? { ...existing, dueAt } : existing)));
    try {
      await api.patch(`/cards/${card.id}`, { due_at: dueAt });
    } catch (e) {
      setError(errorMessage(e));
      await load();
    }
  };

  return (
    <main className="cards-page">
      <div className="cards-page-bar">
        <h1>Cards</h1>
        <span className="spacer" />
        <select aria-label="Sort cards" value={sort} onChange={(event) => setParam("sort", event.target.value === "due" ? null : event.target.value)}>
          {SORT_OPTIONS.map((option) => (
            <option key={option.value} value={option.value}>
              {option.label}
            </option>
          ))}
        </select>
        <CardsFilterMenu
          filters={filters}
          teams={teams}
          labelChoices={labelChoices}
          titleDraft={titleDraft}
          onTitleDraftChange={setTitleDraft}
          onParamChange={setParam}
          onLabelsChange={setLabels}
        />
        <button className="board-button" disabled={activeFilterCount(filters) === 0} onClick={clearFilters}>
          Clear filters
        </button>
        <ViewSwitch
          label="View"
          options={[
            { value: "table", label: "Table", icon: "table" },
            { value: "calendar", label: "Calendar", icon: "calendar" },
          ]}
          value={view}
          onChange={(next) => {
            // The calendar loads by the days it shows and reports them once it is on screen.
            setCards(null);
            setRange(null);
            setParam("view", next === "table" ? null : next);
          }}
        />
      </div>
      {isOffline && <p className="cards-page-note">Cards across boards are not available offline. Open a board to read its saved copy.</p>}
      {error && <p className="form-error cards-page-note">{error}</p>}
      {isTruncated && <p className="cards-page-note">{MAX_SHOWN_NOTE}</p>}
      {isEmptyByFilters && (
        <p className="cardviews-empty">
          No cards match the filters.{" "}
          <button className="link-button" onClick={clearFilters}>
            Clear filters
          </button>
        </p>
      )}
      <div className="cardviews-panel">
        {view === "table" ? (
          isEmptyByFilters ? null : shownCards === null ? (
            <p className="cardviews-empty">{isOffline ? "" : "Loading…"}</p>
          ) : user?.cards_table === "compact" ? (
            <CompactTable
              cards={shownCards}
              sort={sort}
              onSort={(key) => setParam("sort", key === "due" ? null : key)}
              onOpen={openCard}
              onToggleDone={(card, isDone) => void toggleDone(card, isDone)}
            />
          ) : (
            <WorkspaceTable cards={shownCards} onOpen={openCard} onToggleDone={(card, isDone) => void toggleDone(card, isDone)} />
          )
        ) : (
          // Shown before the cards arrive: the calendar reports the days it needs, which starts the load.
          <CardCalendar cards={shownCards ?? []} showBoard onOpen={openCard} onMoveDue={(card, dueAt) => void moveDue(card, dueAt)} onRangeChange={setRange} />
        )}
      </div>
    </main>
  );
}
