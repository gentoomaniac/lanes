import { useState } from "react";
import { useSession } from "../session";
import type { TrelloMember, User } from "../types";
import { UserSearch } from "./UserSearch";

/** Value of the "Someone else" option, which opens a user search instead of picking a user. */
const SEARCH_OPTION = "__search";

/** A Lanes user offered for a Trello member; suggestions come without an email. */
type Candidate = Pick<User, "id" | "name" | "avatar_color"> & { email?: string };

/** Trello member id to chosen Lanes user id ("" skips the member). */
export type MemberMapping = Record<string, string>;

/** Preselects the only suggestion of a member; with several the choice is left to the user. */
export function suggestedMapping(members: TrelloMember[]): MemberMapping {
  return Object.fromEntries(members.map((member) => [member.id, member.suggestions.length === 1 ? member.suggestions[0].id : ""]));
}

/** The API takes null for people that are not mapped. */
export function nullIfSkipped(mapping: MemberMapping): Record<string, string | null> {
  return Object.fromEntries(Object.entries(mapping).map(([trelloId, userId]) => [trelloId, userId || null]));
}

interface TrelloMemberMappingProps {
  members: TrelloMember[];
  mapping: MemberMapping;
  onChange: (mapping: MemberMapping) => void;
}

/** The table that maps Trello members to Lanes users, shared by the file and account imports. */
export function TrelloMemberMapping({ members, mapping, onChange }: TrelloMemberMappingProps) {
  const { user: me } = useSession();
  // Users offered in the dropdowns besides the suggestions: the importer and those found by search.
  const [searchedUsers, setSearchedUsers] = useState<User[]>([]);
  const [searchingFor, setSearchingFor] = useState<string | null>(null);

  const optionsFor = (suggestions: Candidate[]): Candidate[] => {
    const offered: Candidate[] = me ? [me, ...suggestions, ...searchedUsers] : [...suggestions, ...searchedUsers];
    return offered.filter((user, index) => offered.findIndex((other) => other.id === user.id) === index);
  };

  if (members.length === 0) return <p className="hint">The boards have no members.</p>;
  return (
    <table className="import-members">
      <thead>
        <tr>
          <th>In Trello</th>
          <th>In Lanes</th>
        </tr>
      </thead>
      <tbody>
        {members.map((member) => (
          <tr key={member.id}>
            <td>
              {member.full_name || member.username}
              {member.full_name && member.username && <span className="hint"> @{member.username}</span>}
            </td>
            <td>
              <select
                aria-label={`Lanes user for ${member.full_name || member.username}`}
                value={mapping[member.id] ?? ""}
                onChange={(event) => {
                  if (event.target.value === SEARCH_OPTION) setSearchingFor(member.id);
                  else onChange({ ...mapping, [member.id]: event.target.value });
                }}
              >
                <option value="">Skip (do not map)</option>
                {optionsFor(member.suggestions).map((user) => (
                  <option key={user.id} value={user.id}>
                    {user.email ? `${user.name} (${user.email})` : user.name}
                  </option>
                ))}
                <option value={SEARCH_OPTION}>Someone else…</option>
              </select>
              {searchingFor === member.id && (
                <UserSearch
                  excludedUserIds={[]}
                  onPick={(picked) => {
                    setSearchedUsers([...searchedUsers, picked]);
                    onChange({ ...mapping, [member.id]: picked.id });
                    setSearchingFor(null);
                  }}
                />
              )}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
