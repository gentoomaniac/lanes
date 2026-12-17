import { useSession } from "../session";

/** Whether the signed-in admin's right comes from a group of the sign-in provider: the server then leaves what outlasts the group to local admins. */
export function useIsAdminViaSSO(): boolean {
  return !!useSession().user?.is_admin_via_sso;
}

export const LOCAL_ADMIN_ONLY = "Only a local admin can change this: your admin right comes from a group of the sign-in provider.";
