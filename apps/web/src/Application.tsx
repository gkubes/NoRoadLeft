import { ShareActivity, WalkSharingSettings } from "./WalkSharing";
import { GarminLink } from "./GarminLink";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { activityPage, errorMessage, type ActivitySummary, type Neighborhood } from "./api";

export type Destination = "map" | "activities" | "progress" | "plan" | "settings";

const destinations: Array<[Destination, string, string]> = [
  ["map", "Map", "MP"],
  ["activities", "Activities", "AC"],
  ["progress", "Progress", "PR"],
  ["plan", "Plan", "PL"],
  ["settings", "Settings", "ST"],
];

const mobileNavigationPaths: Record<Destination, string> = {
  map: "m3 6 6-3 6 3 6-3v15l-6 3-6-3-6 3zM9 3v15M15 6v15",
  activities: "M4 16.5v1A2.5 2.5 0 0 0 6.5 20c1.4 0 2.5-1 2.5-2.5V16a4 4 0 0 1 .4-1.8L11 9.7a3.8 3.8 0 0 0 .2-1.8C11 6.3 10 5 8.5 5 6.2 5 4 7.8 4 11v1.5m0 2.5h5.1M20 19.5v1a2.5 2.5 0 0 1-5 0V19a4 4 0 0 0-.4-1.8L13 12.7a3.8 3.8 0 0 1-.2-1.8C13 9.3 14 8 15.5 8c2.3 0 4.5 2.8 4.5 6v1.5m-5.1 2.5H20",
  progress: "M3 3v18h18M8 16v-3m5 3V9m5 7V5",
  plan: "M12 3v3m0 7v8M5 6h12.5l3.5 3.5-3.5 3.5H5z",
  settings: "M4 7h8m4 0h4M4 12h3m4 0h9M4 17h11m4 0h1M12 5v4M7 10v4m8 1v4",
};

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
      {destinations.map(([id, label]) => <button key={id} className={active === id ? "active" : ""} onClick={() => onNavigate(id)} aria-current={active === id ? "page" : undefined}>
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d={mobileNavigationPaths[id]} />
        </svg>
        <span>{active === "map" && id === "map" ? "Live" : active === "map" && id === "activities" ? "Walks" : label}</span>
      </button>)}
    </nav>
  </>;
}

function WorkspaceHeader({ destination, onDisconnect }: { destination: Exclude<Destination, "map">; onDisconnect: () => void }) {
  const titles: Record<Exclude<Destination, "map">, [string, string]> = {
    activities: ["Field log", "Activities"],
    progress: ["Exploration report", "Progress"],
    plan: ["Route workbench", "Plan an outing"],
    settings: ["Your account", "Settings"],
  };
  const [kicker, title] = titles[destination];
  return <header className="workspace-header">
    <div><p>{kicker}</p><h1>{title}</h1></div>
    <button className="workspace-account" onClick={onDisconnect}>Sign Out</button>
  </header>;
}

function activityName(activity: ActivitySummary) {
  return activity.source === "garmin" ? "Garmin activity" : "GPX walk";
}

function ActivitiesWorkspace() {
  const [activities, setActivities] = useState<ActivitySummary[]>([]);
  const [selectedId, setSelectedId] = useState<string>();
  const [nextCursor, setNextCursor] = useState<string>();
  const [request, setRequest] = useState<{ cursor?: string }>({});
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    void activityPage(request.cursor, signal).then((page) => {
      if (signal.aborted) return;
      setActivities((current) => request.cursor ? [...current, ...page.items] : page.items);
      setNextCursor(page.nextCursor);
    }).catch((failure) => {
      if (!signal.aborted) setError(errorMessage(failure));
    }).finally(() => {
      if (!signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, [request]);

  const load = (cursor?: string) => {
    setLoading(true);
    setError("");
    setRequest({ cursor });
  };

  const pagination = <div className="activity-pagination">
    {loading && <p role="status">Loading activities…</p>}
    {error && <>
      <p role="alert">{error}</p>
      <button onClick={() => load(request.cursor)}>Retry</button>
    </>}
    {!loading && !error && nextCursor && <button onClick={() => load(nextCursor)}>Load more activities</button>}
  </div>;

  const selected = activities.find(({ id }) => id === selectedId) ?? activities[0];
  if (!selected) return <section className="workspace-empty">
    {loading || error ? pagination : <>
      <h2>Your imported activities will appear here.</h2>
      <p>Connect Garmin in Settings or import a GPX walk from the Map.</p>
    </>}
  </section>;
  return <section className="activities-workspace">
    <div className="activity-list">
      <div className="section-heading"><p>Recent imports</p><span>{activities.length} loaded</span></div>
      {activities.map((activity) => <button key={activity.id} className={activity.id === selected.id ? "active" : ""} onClick={() => setSelectedId(activity.id)}>
        <span className="activity-date">{new Date(activity.createdAt).toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" })}</span>
        <strong>{activityName(activity)}</strong>
        <small>{formatMiles(activity.newlyExploredLengthM)} new coverage</small>
      </button>)}
      {pagination}
    </div>
    <article className="activity-detail">
      <p className="workspace-kicker">Imported {new Date(selected.createdAt).toLocaleString()}</p>
      <h2>{activityName(selected)}</h2>
      <div className="activity-metrics">
        <div><span>New coverage</span><strong>{formatMiles(selected.newlyExploredLengthM)}</strong></div>
        <div><span>Neighborhoods</span><strong>{selected.affectedNeighborhoodIds.length}</strong></div>
        <div><span>Status</span><strong>Completed</strong></div>
      </div>
      <ShareActivity key={selected.id} activityId={selected.id} />
    </article>
  </section>;
}

function ProgressWorkspace({ areas }: { areas: Neighborhood[] }) {
  const totals = areas.reduce((result, area) => ({ explored: result.explored + area.properties.exploredLengthM, eligible: result.eligible + area.properties.totalEligibleLengthM, combined: result.combined + (area.properties.progressWithSharedWalks?.exploredLengthM ?? area.properties.exploredLengthM) }), { explored: 0, eligible: 0, combined: 0 });
  const completion = totals.eligible ? totals.explored / totals.eligible * 100 : 0;
  const ranked = useMemo(() => areas.slice().sort((a, b) => (b.properties.progressWithSharedWalks?.completionPercent ?? b.properties.completionPercent) - (a.properties.progressWithSharedWalks?.completionPercent ?? a.properties.completionPercent)).slice(0, 8), [areas]);
  const started = areas.filter(({ properties }) => properties.exploredLengthM > 0).length;
  return <section className="progress-workspace">
    <div className="progress-summary-grid">
      <article><span>Walked by you</span><strong>{completion.toFixed(2)}%</strong><small>{(totals.eligible ? totals.combined / totals.eligible * 100 : 0).toFixed(2)}% with shared walks</small></article>
      <article><span>Miles explored</span><strong>{miles(totals.explored).toFixed(1)}</strong><small>{miles(totals.eligible).toFixed(1)} eligible miles</small></article>
      <article><span>Neighborhoods started</span><strong>{started} / {areas.length}</strong><small>Any verified coverage</small></article>
    </div>
    <article className="neighborhood-ranking">
      <div className="section-heading"><div><p>Neighborhood coverage</p><span>Current verified progress</span></div></div>
      {ranked.map((area, index) => <div className="ranking-row" key={area.id}>
        <b>{String(index + 1).padStart(2, "0")}</b>
        <div><span>{area.properties.name}</span><progress max={100} value={area.properties.completionPercent} /></div>
        <strong>{area.properties.completionPercent.toFixed(1)}% personal<br />{(area.properties.progressWithSharedWalks?.completionPercent ?? area.properties.completionPercent).toFixed(1)}% with shared walks</strong>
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

type SidewalkPreference = { sidewalksOnly: boolean; onSidewalksOnlyChange: (enabled: boolean) => void };

function SettingsWorkspace({ garminNotice, onDeleteAccount, sidewalksOnly, onSidewalksOnlyChange }:
  SidewalkPreference & { garminNotice: string; onDeleteAccount: () => Promise<void> }) {
  const [status, setStatus] = useState("");
  const [deleting, setDeleting] = useState(false);
  async function removeAccount() {
    if (!window.confirm("Delete your No Road Left account and exploration data? This cannot be undone.")) return;
    setDeleting(true);
    setStatus("Requesting account deletion…");
    try { await onDeleteAccount(); } catch (error) { setStatus(error instanceof Error ? error.message : "Could not delete the account."); setDeleting(false); }
  }
  return <section className="settings-workspace">
    <div className="settings-intro"><p className="workspace-kicker">Connections</p><h2>Activity connections</h2><p>Manage services that automatically add activities to No Road Left.</p></div>
    <div className="connection-list">
      <GarminLink returnNotice={garminNotice} />
    </div>
    <WalkSharingSettings />
    <fieldset className="map-preferences">
      <legend>Map preferences</legend>
      <label><input type="checkbox" checked={sidewalksOnly} onChange={(event) => onSidewalksOnlyChange(event.target.checked)} />
        Show only roads with mapped sidewalks
      </label>
    </fieldset>
    <div className="settings-links">
      <a href="/privacy"><strong>Privacy policy</strong><span>See how your location and activity data is handled</span></a>
      <a href="mailto:privacy@noroadleft.com"><strong>Contact us about your data</strong><span>Email privacy@noroadleft.com</span></a>
    </div>
    <div className="danger-zone"><div><h3>Delete account</h3><p>Permanently delete your No Road Left account and saved exploration data.</p></div><button disabled={deleting} onClick={removeAccount}>{deleting ? "Deleting…" : "Delete account"}</button></div>
    <p className="notice" role="status">{status}</p>
  </section>;
}

export function Application({
  destination,
  onNavigate,
  onDisconnect,
  onDeleteAccount,
  garminNotice,
  sessionNotice,
  areas,
  map,
  sidewalksOnly,
  onSidewalksOnlyChange,
}: {
  destination: Destination;
  onNavigate: (next: Destination) => void;
  onDisconnect: () => void;
  onDeleteAccount: () => Promise<void>;
  garminNotice: string;
  sessionNotice: string;
  areas: Neighborhood[];
  map: ReactNode;
} & SidewalkPreference) {
  let workspace: ReactNode = map;
  if (destination === "activities") workspace = <ActivitiesWorkspace />;
  if (destination === "progress") workspace = <ProgressWorkspace areas={areas} />;
  if (destination === "plan") workspace = <PlanWorkspace />;
  if (destination === "settings") workspace = <SettingsWorkspace garminNotice={garminNotice} onDeleteAccount={onDeleteAccount}
    sidewalksOnly={sidewalksOnly} onSidewalksOnlyChange={onSidewalksOnlyChange} />;
  return <div className={`application-shell${destination === "map" ? " application-map" : ""}`}>
    <AppNavigation active={destination} onNavigate={onNavigate} />
    <div className="application-main">
      {destination !== "map" && <WorkspaceHeader destination={destination} onDisconnect={onDisconnect} />}
      <main className={`workspace workspace-${destination}`}>
        {sessionNotice && <p className="notice" role="status">{sessionNotice}</p>}
        {workspace}
      </main>
    </div>
  </div>;
}
