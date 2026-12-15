/** The app mark: three lanes of different height, plus the name. */
export function Logo() {
  return (
    <span className="logo">
      <svg viewBox="0 0 32 32" width="24" height="24" aria-hidden="true">
        <rect width="32" height="32" rx="7" fill="currentColor" />
        <rect x="6" y="7" width="5" height="18" rx="1.5" fill="var(--logo-lane)" />
        <rect x="13.5" y="7" width="5" height="12" rx="1.5" fill="var(--logo-lane)" />
        <rect x="21" y="7" width="5" height="15" rx="1.5" fill="var(--logo-lane)" />
      </svg>
      Lanes
    </span>
  );
}
