import { useState } from "react";
import { api, errorMessage } from "../../api";
import { useSession } from "../../session";
import type { User } from "../../types";

/** Saves changes to the own profile (`PATCH /me`) and keeps the outcome for the page to show. */
export function useProfilePatch() {
  const { setUser } = useSession();
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");

  const patchProfile = async (patch: Record<string, string | boolean>) => {
    setError("");
    setMessage("");
    try {
      setUser(await api.patch<User>("/me", patch));
      return true;
    } catch (e) {
      setError(errorMessage(e));
      return false;
    }
  };

  return { patchProfile, error, setError, message, setMessage };
}
