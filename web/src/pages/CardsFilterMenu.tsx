import { useEffect, useRef } from "react";
import { colorValue } from "../board/colors";
import type { WorkspaceLabel } from "../cardviews/viewCard";
import { Icon } from "../components/Icon";
import type { Team } from "../types";
import { activeFilterCount, isLabelChosen, toggleLabel, type CardsFilters } from "./cardsFilters";

const MAX_TITLE_FILTER_LENGTH = 200;

interface Props {
  filters: CardsFilters;
  teams: Team[];
  labelChoices: WorkspaceLabel[];
  /** What the title field shows; the page puts it into the URL once typing pauses. */
  titleDraft: string;
  onTitleDraftChange: (title: string) => void;
  onParamChange: (name: string, value: string | null) => void;
  onLabelsChange: (labels: string[]) => void;
}

/** The "Filter cards" button and the popover with all filters of the cards page. */
export function CardsFilterMenu({ filters, teams, labelChoices, titleDraft, onTitleDraftChange, onParamChange, onLabelsChange }: Props) {
  const count = activeFilterCount(filters);
  const menu = useRef<HTMLDetailsElement>(null);

  // A <details> stays open by itself: close it on a press outside and on Escape.
  useEffect(() => {
    const closeOnOutsidePress = (event: PointerEvent) => {
      if (menu.current?.open && event.target instanceof Node && !menu.current.contains(event.target)) menu.current.open = false;
    };
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || !menu.current?.open) return;
      menu.current.open = false;
      menu.current.querySelector("summary")?.focus();
    };
    document.addEventListener("pointerdown", closeOnOutsidePress);
    document.addEventListener("keydown", closeOnEscape);
    return () => {
      document.removeEventListener("pointerdown", closeOnOutsidePress);
      document.removeEventListener("keydown", closeOnEscape);
    };
  }, []);

  return (
    <details ref={menu} className="cards-filter-menu">
      <summary className="board-button cards-filter-button">
        <Icon name="filter" size={16} />
        <span>Filter cards</span>
        {count > 0 && (
          <span className="cards-filter-count" aria-label={`${count} filters active`}>
            {count}
          </span>
        )}
      </summary>
      <div className="cards-filter-popover">
        <label>
          Boards
          <select aria-label="Which boards" value={filters.scope} onChange={(event) => onParamChange("scope", event.target.value === "all" ? null : event.target.value)}>
            <option value="all">All my boards</option>
            <option value="personal">Personal boards</option>
            {teams.map((team) => (
              <option key={team.id} value={`team:${team.id}`}>
                Team: {team.name}
              </option>
            ))}
          </select>
        </label>
        <label className="picker-row">
          <input type="checkbox" checked={filters.isAssignedOnly} onChange={(event) => onParamChange("assigned", event.target.checked ? "true" : null)} />
          Only cards assigned to me
        </label>
        <label className="picker-row">
          <input type="checkbox" checked={filters.isShowingDone} onChange={(event) => onParamChange("done", event.target.checked ? "show" : null)} />
          Show done cards
        </label>
        <input
          type="search"
          aria-label="Filter by title"
          placeholder="Filter by title"
          maxLength={MAX_TITLE_FILTER_LENGTH}
          value={titleDraft}
          onChange={(event) => onTitleDraftChange(event.target.value)}
        />
        {labelChoices.length > 0 && (
          <fieldset className="cards-label-choices">
            <legend>Labels</legend>
            {labelChoices.map((label) => (
              <label key={label.name} className="picker-row">
                <input type="checkbox" checked={isLabelChosen(filters.labels, label.name)} onChange={() => onLabelsChange(toggleLabel(filters.labels, label.name))} />
                <span className="label-chip" style={{ background: colorValue(label.color) }}>
                  {label.name}
                </span>
              </label>
            ))}
          </fieldset>
        )}
      </div>
    </details>
  );
}
