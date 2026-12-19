import { useMemo, useState } from "react";
import { api } from "../api";
import { boardsOfGroups } from "../boardGroups";
import { FormError } from "../components/FormError";
import { useSession } from "../session";
import type { Board, BoardGroups } from "../types";
import { useAction } from "../useAction";
import { useLoad } from "../useLoad";
import {
  browserTimeZone,
  canSwitchOff,
  dueLabel,
  emptySelectionNote,
  filterBoards,
  FREQUENCIES,
  hourLabel,
  MAX_BOARDS,
  pickerBoards,
  SECTION_KEYS,
  type SectionKey,
  SOON_DAYS,
  soonDaysOf,
  summaryState,
  toggleBoard,
  turnOnRequest,
  uses12Hours,
  WEEKDAYS,
  zoneOffer,
} from "./dailySummaryLogic";
import { MailAddressNote } from "./MailAddressNote";
import { isConfirmationSent } from "./mailCopiesLogic";
import type { NotificationSettings } from "./types";

interface Props {
  settings: NotificationSettings | null;
  /** Called with the settings the server answered with. */
  onSaved: (settings: NotificationSettings) => void;
}

const PATH = "/me/notification-settings";
const HOURS = Array.from({ length: 24 }, (_, hour) => hour);

/** The "Summary email" block of the Notifications fieldset: when it comes, from which boards and what is in it. */
export function DailySummarySettings({ settings, onSaved }: Props) {
  const { user } = useSession();
  const { run, error, isBusy } = useAction();
  const [notice, setNotice] = useState("");
  const [query, setQuery] = useState("");
  const [zoneDraft, setZoneDraft] = useState<string | null>(null);
  // What is typed in the days field until it is left: it may be empty on the way to another number.
  const [daysDraft, setDaysDraft] = useState<string | null>(null);
  const is12Hour = useMemo(() => uses12Hours(), []);
  const browserZone = useMemo(browserTimeZone, []);

  // The boards are loaded only for the picker, which shows only while "only these boards" is on.
  const isPicking = settings !== null && !settings.daily_summary_all_boards;
  const { data: boardGroups } = useLoad<BoardGroups>(isPicking ? "/boards" : null);
  const { data: archivedBoards } = useLoad<Board[]>(isPicking ? "/boards/archived" : null);

  if (!settings || !user) return null;
  const state = summaryState(settings);
  if (state === "unavailable") return null;

  const change = (patch: Partial<NotificationSettings>) =>
    run(async () => {
      setNotice("");
      try {
        onSaved(await api.patch<NotificationSettings>(PATH, patch));
      } catch (e) {
        // What the server kept is what the form shows, whatever it answered: the other fields of a
        // turn-on that needed a confirmation, or the values before a change it refused.
        onSaved(await api.get<NotificationSettings>(PATH).catch(() => settings));
        if (!patch.daily_summary || !isConfirmationSent(e)) throw e;
        setNotice(`We mailed a confirmation link to ${user.email}. Open it in this browser to turn the summary email on.`);
      }
    });

  const frequency = settings.daily_summary_frequency;
  const offer = zoneOffer(settings, browserZone);
  const openBoards = boardGroups ? boardsOfGroups(boardGroups) : [];
  const boards = filterBoards(pickerBoards(openBoards, archivedBoards ?? [], settings.daily_summary_boards), query);
  const emptyNote = emptySelectionNote(settings);
  const sectionLabel: Record<SectionKey, string> = {
    daily_summary_overdue: "Overdue",
    daily_summary_due: dueLabel(frequency),
    daily_summary_soon: "Due in the next",
    daily_summary_changed: settings.daily_summary_assigned_only ? "Assigned cards that changed" : "Cards that changed",
    daily_summary_notifications: "Unread notifications",
  };

  return (
    <div className="stack" id="daily-summary-settings">
      <h3>Summary email</h3>
      <p className="hint">One mail that lists what needs your attention: overdue cards, cards that are due soon, cards that changed and your unread notifications. Nothing is sent when there is nothing to say.</p>
      <label className="picker-row">
        <input
          type="checkbox"
          checked={settings.daily_summary}
          disabled={isBusy}
          onChange={(event) => void change(event.target.checked ? turnOnRequest(settings, browserZone) : { daily_summary: false })}
        />{" "}
        Send me a summary by mail
      </label>
      <MailAddressNote state={state} email={user.email} feature="the summary email" />
      {notice && (
        <p className="hint" role="status">
          {notice}
        </p>
      )}
      {!settings.daily_summary_zone_valid && <p className="form-error">Your saved time zone is no longer known, pick one.</p>}

      <div className="row">
        <label>
          Send
          <select value={frequency} disabled={isBusy} onChange={(event) => void change({ daily_summary_frequency: event.target.value as NotificationSettings["daily_summary_frequency"] })}>
            {FREQUENCIES.map(({ value, label }) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </select>
        </label>
        {frequency === "weekly" && (
          <label>
            on
            <select value={settings.daily_summary_weekday} disabled={isBusy} onChange={(event) => void change({ daily_summary_weekday: Number(event.target.value) })}>
              {WEEKDAYS.map(({ value, label }) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
          </label>
        )}
        <label>
          at
          <select value={settings.daily_summary_hour} disabled={isBusy} onChange={(event) => void change({ daily_summary_hour: Number(event.target.value) })}>
            {HOURS.map((hour) => (
              <option key={hour} value={hour}>
                {hourLabel(hour, is12Hour)}
              </option>
            ))}
          </select>
        </label>
      </div>
      <label>
        Time zone
        <input
          value={zoneDraft ?? settings.daily_summary_time_zone ?? ""}
          placeholder={browserZone}
          disabled={isBusy}
          onChange={(event) => setZoneDraft(event.target.value)}
          onBlur={() => {
            const zone = zoneDraft?.trim();
            setZoneDraft(null);
            if (zone && zone !== settings.daily_summary_time_zone) void change({ daily_summary_time_zone: zone });
          }}
        />
      </label>
      {offer && (
        <p className="hint">
          Your browser says {offer}.{" "}
          <button type="button" className="link-button" disabled={isBusy} onClick={() => void change({ daily_summary_time_zone: offer })}>
            Use it
          </button>
        </p>
      )}

      <div className="stack">
        <label className="picker-row">
          <input type="radio" name="summary-boards" checked={settings.daily_summary_all_boards} disabled={isBusy} onChange={() => void change({ daily_summary_all_boards: true })} /> All my boards
        </label>
        <label className="picker-row">
          <input type="radio" name="summary-boards" checked={!settings.daily_summary_all_boards} disabled={isBusy} onChange={() => void change({ daily_summary_all_boards: false })} /> Only these
          boards
        </label>
        {isPicking && (
          <>
            <input type="search" aria-label="Search boards" placeholder="Search boards" value={query} onChange={(event) => setQuery(event.target.value)} />
            <p className="hint">
              {settings.daily_summary_boards.length} of {MAX_BOARDS} selected
            </p>
            {boards.map((board) => (
              <label key={board.id} className="picker-row">
                <input
                  type="checkbox"
                  checked={settings.daily_summary_boards.includes(board.id)}
                  disabled={isBusy || (!settings.daily_summary_boards.includes(board.id) && settings.daily_summary_boards.length >= MAX_BOARDS)}
                  onChange={() => void change({ daily_summary_boards: toggleBoard(settings.daily_summary_boards, board.id) })}
                />{" "}
                {board.title}
                {board.archived && <span className="hint"> (archived)</span>}
              </label>
            ))}
            {emptyNote && <p className="warning-note">{emptyNote}</p>}
          </>
        )}
      </div>

      <div className="stack">
        <label className="picker-row">
          <input type="radio" name="summary-cards" checked={settings.daily_summary_assigned_only} disabled={isBusy} onChange={() => void change({ daily_summary_assigned_only: true })} /> Only cards
          assigned to me
        </label>
        <label className="picker-row">
          <input type="radio" name="summary-cards" checked={!settings.daily_summary_assigned_only} disabled={isBusy} onChange={() => void change({ daily_summary_assigned_only: false })} /> All cards
          on these boards
        </label>
      </div>

      <div className="stack">
        {SECTION_KEYS.map((key) => (
          <label key={key} className="picker-row">
            <input
              type="checkbox"
              checked={settings[key]}
              disabled={isBusy || (settings[key] && !canSwitchOff(settings, key))}
              onChange={(event) => void change({ [key]: event.target.checked })}
            />{" "}
            {sectionLabel[key]}
            {key === "daily_summary_soon" && (
              <>
                {" "}
                <input
                  type="number"
                  aria-label="Days"
                  style={{ width: "4.5em" }}
                  min={SOON_DAYS.min}
                  max={SOON_DAYS.max}
                  value={daysDraft ?? settings.daily_summary_soon_days}
                  disabled={isBusy}
                  onChange={(event) => setDaysDraft(event.target.value)}
                  onBlur={() => {
                    const days = soonDaysOf(daysDraft);
                    setDaysDraft(null);
                    if (days !== null && days !== settings.daily_summary_soon_days) void change({ daily_summary_soon_days: days });
                  }}
                />{" "}
                days
              </>
            )}
          </label>
        ))}
      </div>
      <FormError message={error} />
    </div>
  );
}
