import { Link } from "react-router";
import { dismissRecoveryNotice, useRecoveryCodesLeft } from "../recoveryNotice";
import { recoveryNotice } from "../twoFactor";

/** After a login with a recovery code: how many are left, and where to make new ones. */
export function RecoveryCodesNotice() {
  const left = useRecoveryCodesLeft();
  if (left === null) return null;
  return (
    <p className={left === 0 ? "form-error" : "form-ok"} role="status">
      {recoveryNotice(left)} <Link to="/settings/security#two-factor">Security settings</Link>{" "}
      <button className="button" onClick={dismissRecoveryNotice}>
        OK
      </button>
    </p>
  );
}
