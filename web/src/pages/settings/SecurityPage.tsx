import { SessionsSection } from "../../components/SessionsSection";
import { SignOutEverywhereSection } from "../../components/SignOutEverywhereSection";
import type { Identities } from "../../types";
import { useLoad } from "../../useLoad";
import { OnlineOnly } from "./OnlineOnly";

/** The devices signed in to the account, and the breach button: what protects the login. */
export function SecurityPage() {
  const { data: identities } = useLoad<Identities>("/me/identities");
  const canUnlinkProviders = (identities?.has_password ?? false) && (identities?.identities.length ?? 0) > 0;
  return (
    <div className="stack">
      <h1>Security</h1>
      <OnlineOnly what="This page">
        <SessionsSection />
        <SignOutEverywhereSection canUnlinkProviders={canUnlinkProviders} />
      </OnlineOnly>
    </div>
  );
}
