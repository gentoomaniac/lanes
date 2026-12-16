import { useEffect, useState } from "react";
import { api } from "../api";
import { formatBytes } from "../formatBytes";
import type { Me } from "../types";

/** The "Storage" part of the profile dialog: the files this user uploaded and their limit. */
export function StorageSection() {
  const [me, setMe] = useState<Me | null>(null);
  useEffect(() => {
    api.get<Me>("/me").then(setMe, () => setMe(null));
  }, []);
  if (!me) return null;
  return (
    <fieldset>
      <legend>Storage</legend>
      <p>
        {formatBytes(me.storage_used_bytes)} used{me.storage_limit_mb > 0 ? ` of ${me.storage_limit_mb} MiB` : ", no limit"}
      </p>
      <p className="hint">Attachments and board background photos you uploaded count; deleting them frees the space.</p>
    </fieldset>
  );
}
