import { useEffect, useState } from "react";
import { api } from "./api";
import type { RegistrationInfo } from "./types";

/** How people can sign up right now; null until the server answered. */
export function useRegistrationInfo(): RegistrationInfo | null {
  const [info, setInfo] = useState<RegistrationInfo | null>(null);
  useEffect(() => {
    api.get<RegistrationInfo>("/auth/registration").then(setInfo, () => setInfo(null));
  }, []);
  return info;
}
