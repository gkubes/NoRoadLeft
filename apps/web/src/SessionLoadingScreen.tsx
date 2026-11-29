export function SessionLoadingScreen() {
  return <main className="session-loading-screen" aria-label="No Road Left is checking your session">
    <div className="session-loading-streets" aria-hidden="true">
      <i /><i /><i /><i /><i /><i /><i />
    </div>
    <div className="session-loading-glow" aria-hidden="true" />
    <svg className="session-loading-route" viewBox="0 0 270 386" fill="none" aria-hidden="true">
      <path className="session-loading-track" pathLength="1"
        d="M20 350c25-40 15-90 60-115 40-23 22-75 65-90 43-15 20-67 70-83 27-9 35-30 33-52" />
      <path className="session-loading-route-draw" pathLength="1"
        d="M20 350c25-40 15-90 60-115 40-23 22-75 65-90 43-15 20-67 70-83 27-9 35-30 33-52" />
      <g className="session-loading-route-dot">
        <circle className="session-loading-dot-halo" r="14" />
        <circle className="session-loading-dot-core" r="6" />
        <animateMotion begin=".7s" dur="2.6s" repeatCount="indefinite"
          path="M20 350c25-40 15-90 60-115 40-23 22-75 65-90 43-15 20-67 70-83 27-9 35-30 33-52" />
      </g>
    </svg>
    <div className="session-loading-brand">
      <span className="session-loading-mark"><img src="/brand-mark.svg" alt="" /></span>
      <strong>NO ROAD LEFT</strong>
    </div>
    <div className="session-loading-status" role="status" aria-live="polite">
      <span>Checking your session</span>
      <span className="session-loading-dots" aria-hidden="true"><i /><i /><i /></span>
    </div>
  </main>;
}
