/** The app mark: three lanes and a card tilted into the middle one, plus the name. */
export function Logo() {
  return (
    <span className="logo">
      <svg viewBox="0 0 64 64" width="24" height="24" aria-hidden="true">
        <rect width="64" height="64" rx="14" fill="currentColor" />
        <g fill="var(--logo-lane)">
          <rect x="11" y="12" width="11" height="40" rx="3" fillOpacity=".5" />
          <rect x="26.5" y="12" width="11" height="26" rx="3" fillOpacity=".5" />
          <rect x="42" y="12" width="11" height="33" rx="3" fillOpacity=".5" />
          <rect x="24.5" y="33" width="15" height="12" rx="3" transform="rotate(8 32 39)" />
        </g>
      </svg>
      Lanes
    </span>
  );
}
