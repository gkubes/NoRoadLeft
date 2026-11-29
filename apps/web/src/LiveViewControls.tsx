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

export function MapHeader({ title, subtitle, expanded, onToggle }: {
  title: string;
  subtitle: string;
  expanded: boolean;
  onToggle: () => void;
}) {
  return <button className="live-map-header" type="button" aria-label={expanded ? "Return to current neighborhood" : "Browse Seattle neighborhoods"}
    aria-pressed={expanded} onClick={onToggle}>
    <span className="live-map-mark">
      <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true">
        <path d="M20 10c0 5-8 11-8 11s-8-6-8-11a8 8 0 1 1 16 0Z" /><circle cx="12" cy="10" r="2.5" />
      </svg>
    </span>
    <span className="live-map-heading"><strong>{title}</strong><small>{subtitle}</small></span>
    <svg className="live-map-chevron" width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true">
      <path d={expanded ? "m6 15 6-6 6 6" : "m6 9 6 6 6-6"} />
    </svg>
  </button>;
}
