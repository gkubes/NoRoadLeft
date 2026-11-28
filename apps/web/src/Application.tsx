import { useMemo, useState, type ReactNode } from "react";
import type { Neighborhood } from "./api";

export type Destination = "map" | "activities" | "progress" | "plan" | "settings";

export type ActivitySummary = {
  id: string;
  name: string;
  createdAt: string;
  duplicate: boolean;
  newlyExploredM: number;
  neighborhoods: string[];
};

const destinations: Array<[Destination, string, string]> = [
  ["map", "Map", "MP"],
  ["activities", "Activities", "AC"],
  ["progress", "Progress", "PR"],
  ["plan", "Plan", "PL"],
  ["settings", "Settings", "ST"],
];

const miles = (meters: number) => meters / 1609.344;
const formatMiles = (meters: number) => `${miles(meters).toFixed(2)} mi`;

function AppNavigation({ active, onNavigate }: { active: Destination; onNavigate: (next: Destination) => void }) {
  return <>
    <aside className="app-navigation" aria-label="Application navigation">
      <div className="app-navigation-brand"><img src="/brand-mark.svg" alt="" /><span>No Road<br />Left</span></div>
      <p>Workspaces</p>
      <nav>
        {destinations.map(([id, label, icon]) => <button key={id} className={active === id ? "active" : ""} onClick={() => onNavigate(id)} aria-current={active === id ? "page" : undefined}>
          <i aria-hidden="true">{icon}</i><span>{label}</span>
        </button>)}
      </nav>
    </aside>
    <nav className="mobile-app-navigation" aria-label="Application navigation">
      {destinations.map(([id, label, icon]) => <button key={id} className={active === id ? "active" : ""} onClick={() => onNavigate(id)} aria-current={active === id ? "page" : undefined}>
        <i aria-hidden="true">{icon}</i><span>{label}</span>
      </button>)}
    </nav>
  </>;
}

function WorkspaceHeader({ destination, onDisconnect }: { destination: Destination; onDisconnect: () => void }) {
  const titles: Record<Destination, [string, string]> = {
    map: ["Explore / Seattle", "Coverage map"],
    activities: ["Field log", "Activities"],
    progress: ["Exploration report", "Progress"],
    plan: ["Route workbench", "Plan an outing"],
    settings: ["Account / data control", "Settings"],
  };
  const [kicker, title] = titles[destination];
  return <header className="workspace-header">
    <div><p>{kicker}</p><h1>{title}</h1></div>
    <button className="workspace-account" onClick={onDisconnect}>Disconnect</button>
  </header>;
}

function ActivitiesWorkspace({ activities }: { activities: ActivitySummary[] }) {
  const [selectedId, setSelectedId] = useState(activities[0]?.id);
  const selected = activities.find(({ id }) => id === selectedId) ?? activities[0];
  if (!selected) return <section className="workspace-empty">
    <span>Field log / empty</span>
    <h2>Your imported activities will appear here.</h2>
    <p>Go to the Map workspace and import a GPX walk to start a field log. Exact routes remain private.</p>
  </section>;
  return <section className="activities-workspace">
    <div className="activity-list">
      <div className="section-heading"><p>Recent imports</p><span>{activities.length} this session</span></div>
      {activities.map((activity) => <button key={activity.id} className={activity.id === selected.id ? "active" : ""} onClick={() => setSelectedId(activity.id)}>
        <span className="activity-date">{new Date(activity.createdAt).toLocaleDateString(undefined, { month: "short", day: "numeric" })}</span>
        <strong>{activity.name}</strong>
        <small>{activity.duplicate ? "Previously imported" : `${formatMiles(activity.newlyExploredM)} new coverage`}</small>
      </button>)}
    </div>
    <article className="activity-detail">
      <p className="workspace-kicker">{new Date(selected.createdAt).toLocaleString()}</p>
      <h2>{selected.name}</h2>
      <p>Imported from GPX · {selected.duplicate ? "duplicate detected" : "matching completed"}</p>
      <div className="activity-metrics">
        <div><span>New coverage</span><strong>{formatMiles(selected.newlyExploredM)}</strong></div>
        <div><span>Neighborhoods</span><strong>{selected.neighborhoods.length}</strong></div>
        <div><span>Status</span><strong>{selected.duplicate ? "Existing" : "Added"}</strong></div>
      </div>
      <div className="activity-route-graphic" aria-label="Abstract activity route preview">
        <svg viewBox="0 0 700 380" aria-hidden="true">
          <g>{Array.from({ length: 8 }, (_, index) => <path key={index} d={index % 2 ? `M0 ${40 + index * 36} L700 ${90 + index * 26}` : `M${40 + index * 70} 0 L${130 + index * 60} 380`} />)}</g>
          <path className="activity-route-line" d="M70 320 C150 220 90 145 210 130 C330 115 300 45 425 70 C540 95 500 245 635 85" />
        </svg>
        <span>{selected.neighborhoods.length ? selected.neighborhoods.join(" · ") : "No neighborhood change recorded"}</span>
      </div>
    </article>
  </section>;
}

function ProgressWorkspace({ areas }: { areas: Neighborhood[] }) {
  const totals = areas.reduce((result, area) => ({ explored: result.explored + area.properties.exploredLengthM, eligible: result.eligible + area.properties.totalEligibleLengthM }), { explored: 0, eligible: 0 });
  const completion = totals.eligible ? totals.explored / totals.eligible * 100 : 0;
  const ranked = useMemo(() => areas.slice().sort((a, b) => b.properties.completionPercent - a.properties.completionPercent).slice(0, 8), [areas]);
  const started = areas.filter(({ properties }) => properties.exploredLengthM > 0).length;
  return <section className="progress-workspace">
    <div className="progress-summary-grid">
      <article><span>Seattle coverage</span><strong>{completion.toFixed(2)}%</strong><small>Across eligible streets</small></article>
      <article><span>Miles explored</span><strong>{miles(totals.explored).toFixed(1)}</strong><small>{miles(totals.eligible).toFixed(1)} eligible miles</small></article>
      <article><span>Neighborhoods started</span><strong>{started} / {areas.length}</strong><small>Any verified coverage</small></article>
    </div>
    <article className="neighborhood-ranking">
      <div className="section-heading"><div><p>Neighborhood coverage</p><span>Current verified progress</span></div></div>
      {ranked.map((area, index) => <div className="ranking-row" key={area.id}>
        <b>{String(index + 1).padStart(2, "0")}</b>
        <div><span>{area.properties.name}</span><progress max={100} value={area.properties.completionPercent} /></div>
        <strong>{area.properties.completionPercent.toFixed(1)}%</strong>
      </div>)}
    </article>
  </section>;
}

function PlanWorkspace() {
  const [activity, setActivity] = useState("Walk");
  const [distance, setDistance] = useState("4");
  const [notice, setNotice] = useState("");
  return <section className="plan-workspace">
    <form onSubmit={(event) => { event.preventDefault(); setNotice("Route generation is not connected to the API yet. Your preferences are ready for the routing endpoint."); }}>
      <p className="workspace-kicker">Outing goal</p>
      <div className="segmented-control" aria-label="Activity type">
        {["Walk", "Run", "Dog walk"].map((option) => <button type="button" key={option} className={activity === option ? "active" : ""} onClick={() => setActivity(option)}>{option}</button>)}
      </div>
      <label htmlFor="plan-start">Starting point</label>
      <input id="plan-start" value="Current location" readOnly />
      <label>Target distance</label>
      <div className="distance-options">
        {["2", "4", "6"].map((option) => <button type="button" key={option} className={distance === option ? "active" : ""} onClick={() => setDistance(option)}>{option} mi</button>)}
      </div>
      <fieldset>
        <legend>Route priority</legend>
        <label><input type="checkbox" defaultChecked /> Maximize new streets</label>
        <label><input type="checkbox" /> Avoid steep hills</label>
        <label><input type="checkbox" defaultChecked /> Return as a loop</label>
      </fieldset>
      <button className="generate-route" type="submit">Generate route</button>
      <p className="notice" role="status">{notice}</p>
    </form>
    <div className="plan-preview" aria-label="Illustrative route preview">
      <div className="preview-label"><strong>Illustrative preview</strong><span>{activity} · {distance} mile target</span></div>
      <svg viewBox="0 0 700 700" aria-hidden="true">
        <g>{Array.from({ length: 10 }, (_, index) => <path key={index} d={index % 2 ? `M0 ${55 + index * 58} L700 ${100 + index * 48}` : `M${45 + index * 58} 0 L${140 + index * 52} 700`} />)}</g>
        <path className="planned-route" d="M180 545 C85 450 125 305 260 290 C370 278 340 150 475 135 C590 122 635 245 570 325 C520 388 620 465 525 550 C430 635 270 630 180 545Z" />
        <circle cx="180" cy="545" r="12" />
      </svg>
    </div>
  </section>;
}

function SettingsWorkspace({ onDeleteAccount }: { onDeleteAccount: () => Promise<void> }) {
  const [status, setStatus] = useState("");
  const [deleting, setDeleting] = useState(false);
  async function removeAccount() {
    if (!window.confirm("Delete your No Road Left account and exploration data? This cannot be undone.")) return;
    setDeleting(true);
    setStatus("Requesting account deletion…");
    try { await onDeleteAccount(); } catch (error) { setStatus(error instanceof Error ? error.message : "Could not delete the account."); setDeleting(false); }
  }
  return <section className="settings-workspace">
    <div className="settings-intro"><p className="workspace-kicker">Account / data control</p><h2>Connected accounts</h2><p>Control authentication, activity sources, and private location data.</p></div>
    <div className="connection-list">
      <article><div className="connection-icon google">G</div><div><h3>Google</h3><p>Connected for sign-in and account identity</p></div><span>Connected</span></article>
      <article><div className="connection-icon">GC</div><div><h3>Garmin Connect</h3><p>Automatic import is configured on the server</p></div><span>Server managed</span></article>
      <article><div className="connection-icon">GPX</div><div><h3>GPX file import</h3><p>Upload activity files from the Map workspace</p></div><span>Available</span></article>
    </div>
    <div className="settings-links">
      <a href="/privacy"><strong>Privacy policy</strong><span>How location and activity data is handled</span></a>
      <a href="mailto:privacy@noroadleft.com"><strong>Privacy request</strong><span>Contact privacy@noroadleft.com</span></a>
    </div>
    <div className="danger-zone"><div><h3>Delete account</h3><p>Unenroll this Google account and queue deletion of saved exploration and activity data.</p></div><button disabled={deleting} onClick={removeAccount}>{deleting ? "Deleting…" : "Delete account"}</button></div>
    <p className="notice" role="status">{status}</p>
  </section>;
}

export function Application({
  destination,
  onNavigate,
  onDisconnect,
  onDeleteAccount,
  areas,
  activities,
  map,
}: {
  destination: Destination;
  onNavigate: (next: Destination) => void;
  onDisconnect: () => void;
  onDeleteAccount: () => Promise<void>;
  areas: Neighborhood[];
  activities: ActivitySummary[];
  map: ReactNode;
}) {
  let workspace: ReactNode = map;
  if (destination === "activities") workspace = <ActivitiesWorkspace activities={activities} />;
  if (destination === "progress") workspace = <ProgressWorkspace areas={areas} />;
  if (destination === "plan") workspace = <PlanWorkspace />;
  if (destination === "settings") workspace = <SettingsWorkspace onDeleteAccount={onDeleteAccount} />;
  return <div className="application-shell">
    <AppNavigation active={destination} onNavigate={onNavigate} />
    <div className="application-main">
      <WorkspaceHeader destination={destination} onDisconnect={onDisconnect} />
      <main className={`workspace workspace-${destination}`}>{workspace}</main>
    </div>
  </div>;
}
