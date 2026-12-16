import { formatBytes } from "../formatBytes";
import type { Me } from "../types";
import { useLoad } from "../useLoad";

/** The "Storage" part of the profile dialog: the files this user uploaded and their limit. */
export function StorageSection() {
  const { data: me } = useLoad<Me>("/me");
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
