import { EmailAddressSection } from "../../components/EmailAddressSection";
import { PersonalExportSection } from "../../components/PersonalExportSection";
import { SessionsSection } from "../../components/SessionsSection";
import { TwoFactorSection } from "../../components/TwoFactorSection";
import { SignOutEverywhereSection } from "../../components/SignOutEverywhereSection";
import type { Identities } from "../../types";
import { useLoad } from "../../useLoad";
import { OnlineOnly } from "./OnlineOnly";

/** The address confirmation, two-step verification, the devices signed in to the account, the breach button and the download of one's data. */
export function SecurityPage() {
  const { data: identities } = useLoad<Identities>("/me/identities");
  const canUnlinkProviders = (identities?.has_password ?? false) && (identities?.identities.length ?? 0) > 0;
  return (
    <div className="stack">
      <h1>Security</h1>
      <OnlineOnly what="This page">
        <EmailAddressSection />
        <TwoFactorSection />
        <SessionsSection />
        <SignOutEverywhereSection canUnlinkProviders={canUnlinkProviders} />
        <PersonalExportSection />
      </OnlineOnly>
    </div>
  );
}
