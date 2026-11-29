import { currentWalkInvite } from "./WalkSharing";
import { useCallback, useEffect, useMemo, useRef, useState, type ChangeEvent } from "react";
import { createRoot } from "react-dom/client";
import type { LatLngTuple } from "leaflet";
import { deleteAccount, createBrowserSession, endBrowserSession, SessionRequiredError, errorMessage, importWalk, neighborhoodsIn, seattleId, type Neighborhood } from "./api";
import { Application, type Destination } from "./Application";
import { neighborhoodAt, StreetMap, type MapView } from "./StreetMap";
import { formatPercent, LocationTargetButton, MapHeader } from "./LiveViewControls";
import { HowItWorksPage, LandingPage, PrivacyPage } from "./PublicPages";
import { SessionLoadingScreen } from "./SessionLoadingScreen";
import { takeGarminResult } from "./GarminLink";
import "./styles.css";

type Session = { cityId: string; areas: Neighborhood[] };

const sidewalkPreference = "noroadleft.sidewalks-only";

const miles = (meters: number) => (meters / 1609.344).toFixed(1);

function WalkMap({
  session,
  onAreasChange,
  sidewalksOnly,
}: {
  session: Session;
  sidewalksOnly: boolean;
  onAreasChange: (areas: Neighborhood[]) => void;
}) {
  const { areas } = session;
  const [homeId, setHomeId] = useState(() => {
    let savedId: string | null = null;
    try { savedId = localStorage.getItem("noroadleft.home-neighborhood"); } catch { /* Storage is optional. */ }
    return (areas.find(({ id }) => id === savedId)
      ?? areas.find(({ properties }) => properties.name === "Capitol Hill") ?? areas[0])?.id;
  });
  const [view, setView] = useState<MapView>(() => ({ id: homeId }));
  const previewId = view.preview ? view.id : undefined;
  const [grouped, setGrouped] = useState(false);
  const area = areas.find(({ id }) => id === (previewId ?? view.id));
  const progress = area?.properties;
  const browsing = !view.id && !previewId;
  const [toolsOpen, setToolsOpen] = useState(false);
  const [location, setLocation] = useState<LatLngTuple | null>(null);
  const [locating, setLocating] = useState(false);
  const [locationNotice, setLocationNotice] = useState("");
  const [notice, setNotice] = useState("");
  const [roadNotice, setRoadNotice] = useState("");
  const [importing, setImporting] = useState(false);
  const [keepPrivate, setKeepPrivate] = useState(false);
  const lifecycle = useRef<AbortController | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const sortedAreas = useMemo(
    () => areas.slice().sort((a, b) => a.properties.name.localeCompare(b.properties.name)),
    [areas],
  );
  const selectArea = useCallback((id: string) => {
    setLocationNotice("");
    setToolsOpen(false);
    setView({ id, preview: true });
  }, []);

  const exploreRegion = useCallback((center: LatLngTuple, zoom: number) => {
    setToolsOpen(false);
    setView({ center, zoom });
  }, []);

  function toggleNeighborhoods() {
    setView({ id: browsing ? homeId : undefined });
  }

  function makeHome(id: string) {
    setHomeId(id);
    setView({ id });
    try { localStorage.setItem("noroadleft.home-neighborhood", id); } catch { /* Storage is optional. */ }
  }

  useEffect(() => {
    const controller = new AbortController();
    lifecycle.current = controller;
    return () => controller.abort();
  }, []);

  function locate() {
    if (!navigator.geolocation || !window.isSecureContext) {
      setLocationNotice("Location requires HTTPS or localhost.");
      return;
    }
    const signal = lifecycle.current!.signal;
    setLocating(true);
    setLocationNotice("Finding your location…");
    navigator.geolocation.getCurrentPosition(({ coords }) => {
      if (signal.aborted) return;
      setLocating(false);
      const { latitude, longitude } = coords;
      const area = neighborhoodAt(areas, latitude, longitude);
      if (!area) {
        setLocation(null);
        setLocationNotice("Your location is outside the supported Seattle neighborhoods.");
        return;
      }
      const center: LatLngTuple = [latitude, longitude];
      setLocation(center);
      setView({ id: area.id, center });
      setLocationNotice("");
    }, () => {
      if (signal.aborted) return;
      setLocating(false);
      setLocationNotice("Location unavailable. Try again or choose a neighborhood.");
    }, { timeout: 12000, maximumAge: 30000 });
  }

  async function upload(event: ChangeEvent<HTMLInputElement>) {
    const file = event.currentTarget.files?.[0];
    event.currentTarget.value = "";
    if (!file || importing) return;
    if (!/\.gpx$/i.test(file.name) || file.size > 25 * 1024 * 1024) {
      setNotice("Choose a .gpx track file no larger than 25 MiB.");
      return;
    }
    const signal = lifecycle.current!.signal;
    setImporting(true);
    setNotice("Importing your walk…");
    try {
      const result = await importWalk(file, signal, keepPrivate);
      if (signal.aborted) return;
      if (!result.completed) {
        setNotice("Matching is still running. Reconnect to refresh progress.");
        return;
      }
      const updated = await neighborhoodsIn(session.cityId, signal);
      if (signal.aborted) return;
      onAreasChange(updated);
      setKeepPrivate(false);
      setNotice(result.duplicate ? "This walk was already imported." : "Walk imported. Progress updated.");
    } catch (error) {
      if (!signal.aborted) setNotice(errorMessage(error));
    } finally {
      if (!signal.aborted) setImporting(false);
    }
  }

  const percent = progress && formatPercent(progress.completionPercent);
  const showGroups = grouped && !previewId;
  const title = showGroups ? "Seattle" : progress?.name ?? "Seattle neighborhoods";
  const subtitle = showGroups ? "Zoomed out · progress grouped" : progress
    ? `${previewId ? "Selected on map" : "Current neighborhood"} · ${percent} explored`
    : "Tap a percentage to explore";

  return <section className="map-panel" aria-label="Seattle street map">
    <StreetMap areas={areas} view={view} homeId={homeId} grouped={showGroups} sidewalksOnly={sidewalksOnly} location={location}
      onSelect={selectArea} onExploreRegion={exploreRegion} onGrouped={setGrouped} onStatus={setRoadNotice} />
    <div className="live-map-top">
      <MapHeader title={title} subtitle={subtitle} expanded={browsing} onToggle={toggleNeighborhoods} />
      <button className="map-tools-toggle" type="button" aria-label="Map tools" aria-expanded={toolsOpen}
        onClick={() => setToolsOpen(!toolsOpen)}>⋯</button>
      {toolsOpen && <div className="map-tools">
        <label htmlFor="area">Seattle neighborhood</label>
        <select id="area" value={previewId ?? view.id ?? ""} onChange={(event) => selectArea(event.target.value)}>
          <option value="" disabled>Choose a neighborhood</option>
          {sortedAreas.map(({ id, properties }) => <option key={id} value={id}>{properties.name}</option>)}
        </select>
        <button className="button primary" disabled={importing} onClick={() => fileInput.current?.click()}>
          Import a GPX walk
        </button>
        <label className="walk-import-privacy"><input type="checkbox" checked={keepPrivate} disabled={importing} onChange={(event) => setKeepPrivate(event.target.checked)} /> Keep this import private</label>
        <ul className="map-legend" aria-label="Street status">
          <li>Completed</li><li>Partial</li><li>Unvisited</li>
        </ul>
      </div>}
      {!toolsOpen && !showGroups && !previewId && progress && <section className="live-progress" aria-label="Completion">
        <span>{progress.name}</span>
        <div><strong>{percent}</strong><small>of {miles(progress.totalEligibleLengthM)} mi</small></div>
      </section>}
      <input ref={fileInput} type="file" accept=".gpx,application/gpx+xml" hidden onChange={upload} />
      <p className="map-notice" role="status">{notice || roadNotice}</p>
    </div>
    {previewId && progress ? <section className="neighborhood-sheet" aria-label="Neighborhood details">
      <p>Neighborhood</p>
      <h2>{progress.name}</h2>
      <dl>
        <div><dt>explored</dt><dd>{percent}</dd></div>
        <div><dt>completed</dt><dd>{miles(progress.exploredLengthM)} mi</dd></div>
        <div><dt>remaining</dt><dd>{miles(Math.max(0, progress.totalEligibleLengthM - progress.exploredLengthM))} mi</dd></div>
      </dl>
      <button type="button" onClick={() => makeHome(previewId)}>Make this my neighborhood <span aria-hidden="true">→</span></button>
    </section> : <>
      {showGroups && <p className="map-zoom-hint">
        <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true">
          <circle cx="10" cy="10" r="6" /><path d="m14.5 14.5 5 5M7 10h6m-3-3v6" />
        </svg>
        Zoom in for neighborhood detail
      </p>}
      <div className="live-location-control">
        <p className="live-location-notice" role="status">{locationNotice}</p>
        <LocationTargetButton locating={locating} onLocate={locate} />
      </div>
    </>}
  </section>;
}

const garminResult = takeGarminResult();
try {
  sessionStorage.removeItem("noroadleft.session");
  sessionStorage.removeItem("noroadleft.garmin-return-session");
} catch {
  // Browser storage may be disabled.
}

function App() {
  const [session, setSession] = useState<Session | null>(null);
  const [checkingSession, setCheckingSession] = useState(() => window.location.pathname === "/");
  const [sidewalksOnly, setSidewalksOnly] = useState(() => {
    try { return localStorage.getItem(sidewalkPreference) === "true"; } catch { return false; }
  });
  const [destination, setDestination] = useState<Destination>("map");
  const [notice, setNotice] = useState(garminResult);
  const [sessionNotice, setSessionNotice] = useState("");
  const [garminNotice, setGarminNotice] = useState(garminResult);
  const pending = useRef<AbortController | null>(null);
  const accessTitle = useRef<HTMLHeadingElement>(null);
  const disconnected = useRef(false);

  useEffect(() => {
    if (!session && disconnected.current) accessTitle.current?.focus();
  }, [session]);

  useEffect(() => () => pending.current?.abort(), []);

  const loadSession = useCallback(async (token?: string, initialCheck = false) => {
    pending.current?.abort();
    const controller = new AbortController();
    pending.current = controller;
    const { signal } = controller;
    const startedAt = performance.now();
    if (token) setNotice("Connecting…");
    try {
      if (token) await createBrowserSession(token, signal);
      const cityId = await seattleId(signal);
      const areas = await neighborhoodsIn(cityId, signal);
      if (!signal.aborted) {
        setSession({ cityId, areas });
        setDestination(garminResult || currentWalkInvite() ? "settings" : "map");
        setNotice("");
      }
    } catch (error) {
      if (!signal.aborted && (token || !(error instanceof SessionRequiredError))) {
        setNotice([garminResult, errorMessage(error)].filter(Boolean).join(" "));
      }
    } finally {
      if (initialCheck && !signal.aborted) {
        const remaining = Math.max(0, 700 - (performance.now() - startedAt));
        await new Promise<void>((resolve) => window.setTimeout(resolve, remaining));
        if (!signal.aborted) setCheckingSession(false);
      }
    }
  }, []);

  useEffect(() => {
    if (window.location.pathname === "/") void loadSession(undefined, true);
  }, [loadSession]);

  const cityId = session?.cityId;
  useEffect(() => {
    if (destination !== "progress" || !cityId) return;
    const controller = new AbortController();
    const { signal } = controller;
    void neighborhoodsIn(cityId, signal).then((areas) => {
      if (!signal.aborted) setSession((current) => current ? { ...current, areas } : current);
    }).catch((error) => {
      if (!signal.aborted) setSessionNotice(errorMessage(error));
    });
    return () => controller.abort();
  }, [cityId, destination]);

  if (checkingSession) return <SessionLoadingScreen />;

  if (!session) {
    const path = window.location.pathname.replace(/\/$/, "") || "/";
    if (path === "/how-it-works") return <HowItWorksPage />;
    if (path === "/privacy") return <PrivacyPage />;
    return <LandingPage onSignIn={loadSession} notice={notice || (currentWalkInvite() ? "Sign in to view your walk sharing invitation." : "")} accessTitle={accessTitle} />;
  }

  const disconnect = () => {
    pending.current?.abort();
    disconnected.current = true;
    setSessionNotice("");
    setGarminNotice("");
    setDestination("map");
    setSession(null);
  };

  const signOut = async () => {
    try {
      await endBrowserSession();
      disconnect();
    } catch (error) {
      setSessionNotice(errorMessage(error));
    }
  };

  const removeAccount = async () => {
    const controller = new AbortController();
    pending.current = controller;
    await deleteAccount(controller.signal);
    setNotice("Your account deletion request was received.");
    disconnect();
  };

  const updateAreas = (areas: Neighborhood[]) => setSession((current) => current ? { ...current, areas } : current);

  return <Application
    destination={destination}
    onNavigate={setDestination}
    onDisconnect={() => void signOut()}
    onDeleteAccount={removeAccount}
    garminNotice={garminNotice}
    sessionNotice={sessionNotice}
    areas={session.areas}
    sidewalksOnly={sidewalksOnly}
    onSidewalksOnlyChange={(enabled) => {
      setSidewalksOnly(enabled);
      try { localStorage.setItem(sidewalkPreference, String(enabled)); } catch { /* Storage is optional. */ }
    }}
    map={<WalkMap key="connected" session={session} onAreasChange={updateAreas} sidewalksOnly={sidewalksOnly} />}
  />;
}

createRoot(document.getElementById("root")!).render(<App />);
