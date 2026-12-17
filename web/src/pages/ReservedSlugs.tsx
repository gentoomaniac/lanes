import { useState } from "react";
import { api, errorMessage } from "../api";
import { FormError } from "../components/FormError";
import { useLoad } from "../useLoad";

interface ReservedSlug {
  slug: string;
}

/** The short names of deleted boards, which stay taken until an admin releases them (against squatting). */
export function ReservedSlugs() {
  const { data: slugs, setData: setSlugs, error: loadError } = useLoad<ReservedSlug[]>("/admin/board-slugs", []);
  const [releaseError, setReleaseError] = useState("");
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
            <button className="button" onClick={() => void release(slug)}>
              Release {slug}
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}
