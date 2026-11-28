import "./live-view.css";

export function formatPercent(value: number) {
  if (value > 0 && value < 0.01) return "<0.01%";
  if (value < 100 && value >= 99.995) return ">99.99%";
  return `${Number(value.toFixed(2))}%`;
}

export function LocationTargetButton({ locating, onLocate }: { locating: boolean; onLocate: () => void }) {
  return <button type="button" className="location-target-button" aria-label="My location"
    title="My location" disabled={locating} onClick={onLocate}>
    <svg width="23" height="23" viewBox="0 0 24 24" fill="none" stroke="currentColor"
      strokeWidth="2" strokeLinecap="round" aria-hidden="true">
      <circle cx="12" cy="12" r="7" />
      <circle cx="12" cy="12" r="2" />
      <path d="M12 2v3m0 14v3M2 12h3m14 0h3" />
    </svg>
  </button>;
}
