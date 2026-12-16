import { useState } from "react";
import { Avatar } from "../components/Avatar";
import { Icon } from "../components/Icon";
import { Popover } from "../components/Popover";
import { useShortcut } from "../components/useShortcut";
import { useSession } from "../session";
import { useBoard } from "./BoardContext";
import { colorValue } from "./colors";
import { DUE_FILTER_LABELS, EMPTY_FILTER, LINK_FILTER_LABELS, ME, NONE, toggled, type DueFilter, type LinkFilter } from "./filter";

/** The header's Filter button (shortcut `f`) with its panel, and the "N cards match" status. */
export function BoardFilter() {
  const { view, filter, setFilter, isFiltering, isCardShown } = useBoard();
  const { user } = useSession();
  const [isOpen, setIsOpen] = useState(false);
  useShortcut("f", () => setIsOpen(true));

  const matchCount = view.cards.filter(isCardShown).length;

  return (
    <>
      <Popover
        button={
          <>
            <Icon name="filter" size={16} /> <span className="board-button-label">Filter</span>
          </>
        }
        buttonClassName={`board-button ${isFiltering ? "active" : ""}`}
        buttonTitle="Filter cards (f)"
        title="Filter cards"
        isOpen={isOpen}
        onOpenChange={setIsOpen}
      >
        {() => (
          <div className="filter-panel">
            <label className="filter-group">
              Keyword
              <input data-autofocus placeholder="Title, label or member" value={filter.keyword} onChange={(event) => setFilter({ ...filter, keyword: event.target.value })} />
            </label>

            <fieldset className="filter-group">
              <legend>Labels</legend>
              <label className="picker-row">
                <input type="checkbox" checked={filter.labels.includes(NONE)} onChange={() => setFilter({ ...filter, labels: toggled(filter.labels, NONE) })} />
                No labels
              </label>
              {view.labels.map((label) => (
                <label key={label.id} className="picker-row">
                  <input type="checkbox" checked={filter.labels.includes(label.id)} onChange={() => setFilter({ ...filter, labels: toggled(filter.labels, label.id) })} />
                  <span className="label-swatch filter-swatch" style={{ background: colorValue(label.color) }}>
                    {label.name}
                  </span>
                </label>
              ))}
            </fieldset>

            <fieldset className="filter-group">
              <legend>Members</legend>
              <label className="picker-row">
                <input type="checkbox" checked={filter.members.includes(NONE)} onChange={() => setFilter({ ...filter, members: toggled(filter.members, NONE) })} />
                No members
              </label>
              {user && (
                <label className="picker-row">
                  <input type="checkbox" checked={filter.members.includes(ME)} onChange={() => setFilter({ ...filter, members: toggled(filter.members, ME) })} />
                  Cards assigned to me
                </label>
              )}
              {view.members
                .filter((member) => member.user_id !== user?.id)
                .map((member) => (
                  <label key={member.user_id} className="picker-row">
                    <input type="checkbox" checked={filter.members.includes(member.user_id)} onChange={() => setFilter({ ...filter, members: toggled(filter.members, member.user_id) })} />
                    <Avatar name={member.name} color={member.avatar_color} url={member.avatar_url} size="sm" bot={member.bot} /> {member.name}
                  </label>
                ))}
            </fieldset>

            <fieldset className="filter-group">
              <legend>Due date</legend>
              {(Object.keys(DUE_FILTER_LABELS) as DueFilter[]).map((due) => (
                <label key={due} className="picker-row">
                  <input type="radio" name="due-filter" checked={filter.due === due} onChange={() => setFilter({ ...filter, due })} />
                  {DUE_FILTER_LABELS[due]}
                </label>
              ))}
              {filter.due && (
                <button className="link-button" onClick={() => setFilter({ ...filter, due: null })}>
                  Any due date
                </button>
              )}
            </fieldset>

            <fieldset className="filter-group">
              <legend>Links</legend>
              {(Object.keys(LINK_FILTER_LABELS) as LinkFilter[]).map((link) => (
                <label key={link} className="picker-row">
                  <input type="checkbox" checked={filter.links.includes(link)} onChange={() => setFilter({ ...filter, links: toggled(filter.links, link) as LinkFilter[] })} />
                  {LINK_FILTER_LABELS[link]}
                </label>
              ))}
            </fieldset>

            {isFiltering && (
              <button className="button" onClick={() => setFilter(EMPTY_FILTER)}>
                Clear filter
              </button>
            )}
          </div>
        )}
      </Popover>
      {isFiltering && (
        <span className="filter-status" role="status">
          {matchCount} {matchCount === 1 ? "card matches" : "cards match"} ·{" "}
          <button className="link-button" onClick={() => setFilter(EMPTY_FILTER)}>
            Clear
          </button>
        </span>
      )}
    </>
  );
}
