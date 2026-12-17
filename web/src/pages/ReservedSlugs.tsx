import { useState } from "react";
import { api, errorMessage } from "../api";
import { FormError } from "../components/FormError";
import { useSession } from "../session";
import { useLoad } from "../useLoad";

interface ReservedSlug {
  slug: string;
}

/** The short names of deleted boards, which stay taken until an admin releases them (against squatting). */
export function ReservedSlugs() {
  const { data: slugs, setData: setSlugs, error: loadError } = useLoad<ReservedSlug[]>("/admin/board-slugs", []);
  const [releaseError, setReleaseError] = useState("");
  // An admin whose right a group gave may not release names: a free name can be taken for a board of theirs.
  const isViaSSO = !!useSession().user?.is_admin_via_sso;
  const error = releaseError || loadError;

  const release = async (slug: string) => {
    setReleaseError("");
    try {
      await api.delete(`/admin/board-slugs/${slug}`);
      setSlugs((current) => current.filter((reserved) => reserved.slug !== slug));
    } catch (problem) {
      setReleaseError(errorMessage(problem));
    }
  };

  if (slugs.length === 0 && !error) return null;
  return (
    <section className="stack">
      <h3>Reserved short names</h3>
      <p className="hint">
        These names belonged to boards that were deleted, so that an old LT-42 never leads to another board by chance. Release one to make it free again.
      </p>
      <FormError message={error} />
      <ul className="stack">
        {slugs.map(({ slug }) => (
          <li key={slug} className="row">
            <code>{slug}</code>
            <button className="button" disabled={isViaSSO} title={isViaSSO ? "Only a local admin can release a board name" : undefined} onClick={() => void release(slug)}>
              Release {slug}
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}
