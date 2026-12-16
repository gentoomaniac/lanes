import { useEffect, useState } from "react";
import { api } from "./api";
import { useOnline } from "./online";
import type { RegistrationInfo } from "./types";

/** How people can sign up right now; null until the server answered (asked again when the connection is back after a failed read). */
export function useRegistrationInfo(): RegistrationInfo | null {
  const [info, setInfo] = useState<RegistrationInfo | null>(null);
  const { connectionEpoch } = useOnline();
  useEffect(() => {
    api.get<RegistrationInfo>("/auth/registration").then(setInfo, () => {});
  }, [connectionEpoch]);
  return info;
}
