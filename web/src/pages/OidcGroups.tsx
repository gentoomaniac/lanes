import { useState, type FormEvent } from "react";
import { api } from "../api";
import { useConfirm } from "../components/Confirm";
import { FormError } from "../components/FormError";
import type { GroupMapping, GroupMappings, MyGroups, NamedRef, ServerSettings, TeamRole } from "../types";
import { useAction } from "../useAction";
import { useLoad } from "../useLoad";
import { LOCAL_ADMIN_ONLY, useIsAdminViaSSO } from "./localAdminOnly";

const roles: TeamRole[] = ["member", "admin", "owner"];

/** Teams from the groups claim of the OIDC provider: the claim's name and the table of group mappings. */
export function OidcGroups({ settings, onSaved }: { settings: ServerSettings; onSaved: (settings: ServerSettings) => void }) {
  const { data: loaded, error: loadError } = useLoad<GroupMappings>("/admin/oidc/group-mappings");
  const { data: teams, error: teamsError } = useLoad<NamedRef[]>("/admin/teams");
  // Only suggestions: the form works without them.
  const { data: mine } = useLoad<MyGroups>("/admin/oidc/my-groups");
  if (!loaded || !teams) {
    return (
      <section className="admin-section stack">
        <h2>Teams from groups</h2>
        {loadError || teamsError ? <p className="form-error">{loadError || teamsError}</p> : <p className="page-message">Loading…</p>}
      </section>
    );
  }
  return <GroupsForm settings={settings} onSaved={onSaved} loaded={loaded} teams={teams} suggestions={mine?.groups ?? []} />;
}

function GroupsForm({
  settings,
  onSaved,
  loaded,
  teams,
  suggestions,
}: {
  settings: ServerSettings;
  onSaved: (settings: ServerSettings) => void;
  loaded: GroupMappings;
  teams: NamedRef[];
  suggestions: string[];
}) {
  const isViaSSO = useIsAdminViaSSO();
  const [claim, setClaim] = useState(settings.oidc_groups_claim);
  const [grantAdmin, setGrantAdmin] = useState(settings.oidc_groups_grant_admin);
  const [mappings, setMappings] = useState<GroupMapping[]>(loaded.mappings);
  const [grantedMembers, setGrantedMembers] = useState(loaded.granted_members);
  const [grantedAdmins, setGrantedAdmins] = useState(loaded.granted_admins);
  const [status, setStatus] = useState("");
  const { run, error } = useAction();
  const confirm = useConfirm();

  const change = (index: number, patch: Partial<GroupMapping>) => setMappings(mappings.map((m, i) => (i === index ? { ...m, ...patch } : m)));
  const add = () => setMappings([...mappings, { group: "", team_id: teams[0]?.id ?? "", role: "member" }]);
  // A mapping to instance admin has neither a team nor a role.
  const setTarget = (index: number, teamId: string) => change(index, teamId === "" ? { team_id: "", role: "" } : { team_id: teamId, role: mappings[index].role || "member" });
  const remove = (index: number) => setMappings(mappings.filter((_, i) => i !== index));

  const save = (event: FormEvent) => {
    event.preventDefault();
    setStatus("");
    void run(async () => {
      if (mappings.some((m) => !m.group)) {
        throw new Error("Every mapping needs a group.");
      }
      // The server refuses a mapping to Instance admin while the switch is off, so the page leaves those out.
      const toSave = grantAdmin ? mappings : mappings.filter((m) => m.team_id !== "");
      const isEmptying = settings.oidc_groups_claim !== "" && claim.trim() === "";
      if (isEmptying) {
        const isConfirmed = await confirm({
          title: "Turn off teams from groups",
          message: `${grantedMembers} team memberships that groups gave become ordinary memberships and stay until someone removes them. Nobody is removed from a team now, and nothing is synced from now on.${
            grantedAdmins > 0 ? ` ${grantedAdmins} instance admins that groups made lose the admin right now.` : ""
          }`,
          confirmLabel: "Turn off",
          danger: true,
        });
        if (!isConfirmed) return;
      }
      if (grantAdmin && !settings.oidc_groups_grant_admin) {
        const isConfirmed = await confirm({
          title: "Let groups make instance admins",
          message:
            "People in a group that is mapped to Instance admin become admins when they sign in with the OIDC provider, and lose the right at a sign-in after they left the group. The right works in sessions made with SSO only, never with a password or an API token. Whoever controls the provider, or can put themselves into such a group, gets full control of this instance. Keep at least one admin who signs in with a password.",
          confirmLabel: "Turn on",
          danger: true,
        });
        if (!isConfirmed) return;
      }
      if (!grantAdmin && settings.oidc_groups_grant_admin) {
        const isConfirmed = await confirm({
          title: "Turn off admins from groups",
          message: `${grantedAdmins} instance admins that groups made lose the admin right now, and the mappings to Instance admin are removed.`,
          confirmLabel: "Turn off",
          danger: true,
        });
        if (!isConfirmed) return;
      }
      if (claim !== settings.oidc_groups_claim || grantAdmin !== settings.oidc_groups_grant_admin) {
        const patch: Partial<ServerSettings> = { oidc_groups_claim: claim };
        if (grantAdmin !== settings.oidc_groups_grant_admin) patch.oidc_groups_grant_admin = grantAdmin;
        onSaved(await api.patch<ServerSettings>("/admin/settings", patch));
      }
      const saved = await api.put<GroupMappings>("/admin/oidc/group-mappings", { mappings: toSave });
      setMappings(saved.mappings);
      setGrantedMembers(saved.granted_members);
      setGrantedAdmins(saved.granted_admins);
      setStatus("Saved.");
    });
  };

  return (
    <form className="admin-section stack" onSubmit={save}>
      <h2>Teams from groups</h2>
      <p className="hint">
        When the claim below is set, signing in with the OIDC provider gives people the team roles that their groups are mapped to, and takes back what an earlier sign-in gave when they
        left the group. Memberships that someone added by hand are never changed. Groups are read at sign-in only: a person who leaves a group keeps the team until their next SSO sign-in
        (sign out everywhere ends sessions sooner), and a team role stays in password sessions and with API tokens meanwhile. Teams from groups apply to the generic OIDC provider only.
      </p>
      <p className="hint">
        Map only groups that your identity administrators alone can change, never a claim built from something people edit themselves: whoever can put themselves in a mapped group gets
        its team access. Group names are matched exactly (case, spaces and all); where your provider offers group ids or full paths, use them, as a name can be re-created by someone else
        after a rename. The provider must put the groups into the ID token: add the scope or mapper that does it (Keycloak: a Group Membership mapper with "Add to ID token") and, for a
        scope, to the scopes above. The group field suggests the groups you were signed in with, when you signed in with this provider after the claim was set.
      </p>
      <label>
        Claim of the ID token with the groups
        <input value={claim} maxLength={100} placeholder="groups" onChange={(e) => setClaim(e.target.value)} />
        <span className="hint">Leave it empty to turn teams from groups off. A person without the claim counts as being in no group.</span>
      </label>
      <label className="row">
        <input type="checkbox" checked={grantAdmin} onChange={(e) => setGrantAdmin(e.target.checked)} />
        Let groups make people instance admins
      </label>
      <p className="hint">
        Off by default. Turning it on lets a mapping below give the admin right of this instance. It applies in sessions made with the OIDC provider only (not with a password, not with an API
        token), and a person who left the group loses it at their next SSO sign-in. An admin whose right you take away by hand stays without it while the group still gives it. There is always a
        local admin besides them: the last admin who signs in by other means cannot be removed. Turning the switch off takes the right from everyone a group made admin.
      </p>
      <datalist id="oidc-my-groups">
        {suggestions.map((group) => (
          <option key={group} value={group} />
        ))}
      </datalist>
      {mappings.map((mapping, index) => (
        <div className="row" key={index}>
          <input aria-label="Group" list="oidc-my-groups" value={mapping.group} maxLength={255} placeholder="Group" onChange={(e) => change(index, { group: e.target.value })} />
          <select aria-label="Team" value={mapping.team_id} onChange={(e) => setTarget(index, e.target.value)}>
            <option value="" disabled={!grantAdmin}>
              Instance admin
            </option>
            {teams.map((team) => (
              <option key={team.id} value={team.id}>
                {team.name}
              </option>
            ))}
          </select>
          {mapping.team_id !== "" && (
            <select aria-label="Role" value={mapping.role} onChange={(e) => change(index, { role: e.target.value as TeamRole })}>
              {roles.map((role) => (
                <option key={role} value={role}>
                  {role}
                </option>
              ))}
            </select>
          )}
          <button type="button" className="button" onClick={() => remove(index)}>
            Remove
          </button>
        </div>
      ))}
      <div className="row">
        <button type="button" className="button" onClick={add} disabled={teams.length === 0}>
          Add mapping
        </button>
        <button className="button primary" disabled={isViaSSO} title={isViaSSO ? LOCAL_ADMIN_ONLY : undefined}>
          Save
        </button>
      </div>
      <FormError message={error} />
      {status && <p className="form-ok">{status}</p>}
    </form>
  );
}
