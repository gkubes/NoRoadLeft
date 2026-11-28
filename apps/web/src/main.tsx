import { useCallback, useEffect, useMemo, useRef, useState, type ChangeEvent } from "react";
import { createRoot } from "react-dom/client";
import type { LatLngTuple } from "leaflet";
import { deleteAccount, createBrowserSession, endBrowserSession, SessionRequiredError, errorMessage, importWalk, neighborhoodsIn, seattleId, type Neighborhood, type RoadStatus } from "./api";
import { Application, type ActivitySummary, type Destination } from "./Application";
import { neighborhoodAt, roadColors, StreetMap, type MapView } from "./StreetMap";
import { formatPercent, LocationTargetButton } from "./LiveViewControls";
import { HowItWorksPage, LandingPage, PrivacyPage } from "./PublicPages";
import { takeGarminResult } from "./GarminLink";
import "./styles.css";

type Session = { cityId: string; areas: Neighborhood[] };

const miles = (meters: number) => (meters / 1609.344).toFixed(2);

function Progress({ area }: { area?: Neighborhood }) {
  const progress = area?.properties;
  return <section className="progress" aria-label="Completion">
    <p>{progress?.name ?? "Neighborhood progress"}</p>
    <strong id="percent">{progress ? formatPercent(progress.completionPercent) : "—"}</strong>
    {progress && <span id="percent-label">complete</span>}
    <progress max={100} value={progress?.completionPercent ?? 0} aria-label="Neighborhood completion" />
    <p className="distance">{progress
      ? `${miles(progress.exploredLengthM)} of ${miles(progress.totalEligibleLengthM)} mi explored`
      : "Connect to see your walking progress."}</p>
  </section>;
}

const roadStatuses: RoadStatus[] = ["completed", "partial", "unvisited"];

function WalkMap({
  session,
  onAreasChange,
  onImport,
}: {
  session: Session;
  onAreasChange: (areas: Neighborhood[]) => void;
  onImport: (activity: ActivitySummary) => void;
}) {
  const [areas, setAreas] = useState(session?.areas);
  const [view, setView] = useState<MapView | null>(() => {
    const initial = session?.areas.find((area) => area.properties.name === "Capitol Hill") ?? session?.areas[0];
    return initial ? { id: initial.id } : null;
  });
  const [location, setLocation] = useState<LatLngTuple | null>(null);
  const [locating, setLocating] = useState(false);
  const [locationNotice, setLocationNotice] = useState("");
  const [notice, setNotice] = useState("");
  const [roadNotice, setRoadNotice] = useState("");
  const [importing, setImporting] = useState(false);
  const lifecycle = useRef<AbortController | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const sortedAreas = useMemo(
    () => areas?.slice().sort((a, b) => a.properties.name.localeCompare(b.properties.name)),
    [areas],
  );
  const selectArea = useCallback((id: string) => {
    setNotice("");
    setLocationNotice("");
    setView({ id });
  }, []);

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
      const area = neighborhoodAt(areas ?? [], latitude, longitude);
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
    if (!file || !session || importing) return;
    if (!/\.gpx$/i.test(file.name) || file.size > 25 * 1024 * 1024) {
      setNotice("Choose a .gpx track file no larger than 25 MiB.");
      return;
    }
    const signal = lifecycle.current!.signal;
    setImporting(true);
    setNotice("Importing your walk…");
    try {
      const result = await importWalk(file, signal);
      if (signal.aborted) return;
      if (!result.completed) {
        setNotice("Matching is still running. Reconnect to refresh progress.");
        return;
      }
      const updated = await neighborhoodsIn(session.cityId, signal);
      if (signal.aborted) return;
      const previous = new Map((areas ?? []).map((area) => [String(area.id), area]));
      const changed = updated.filter((area) => area.properties.exploredLengthM > (previous.get(String(area.id))?.properties.exploredLengthM ?? 0));
      const newlyExploredM = changed.reduce((total, area) => total + area.properties.exploredLengthM - (previous.get(String(area.id))?.properties.exploredLengthM ?? 0), 0);
      setAreas(updated);
      onAreasChange(updated);
      onImport({
        id: result.id,
        name: file.name.replace(/\.gpx$/i, "") || "Imported walk",
        createdAt: new Date().toISOString(),
        duplicate: result.duplicate,
        newlyExploredM,
        neighborhoods: changed.map((area) => area.properties.name),
      });
      setNotice(result.duplicate ? "This walk was already imported." : "Walk imported. Progress updated.");
    } catch (error) {
      if (!signal.aborted) setNotice(errorMessage(error));
    } finally {
      if (!signal.aborted) setImporting(false);
    }
  }

  return <>
    <aside className="sidebar" aria-label="Neighborhood progress">
      <h1>Map View</h1>
      <label className="field" htmlFor="area">Seattle neighborhood</label>
      <select id="area" disabled={!sortedAreas?.length} value={view?.id ?? ""}
        onChange={(event) => selectArea(event.target.value)}>
        {!sortedAreas?.length && <option value="">Choose a neighborhood</option>}
        {sortedAreas?.map((area) => <option key={area.id} value={area.id}>{area.properties.name}</option>)}
      </select>
      <Progress area={areas?.find((area) => area.id === view?.id)} />
      <button className="button primary" disabled={!session || importing} onClick={() => fileInput.current?.click()}>
        Import a GPX walk
      </button>
      <input ref={fileInput} type="file" accept=".gpx,application/gpx+xml" hidden onChange={upload} />
      <p className="notice" role="status">{notice}</p>
      <p className="notice" role="status">{roadNotice}</p>
    </aside>
    {session && areas && <section className="map-panel" aria-label="Seattle street map">
      <StreetMap areas={areas} view={view} location={location}
        onSelect={selectArea} onStatus={setRoadNotice} />
      <div className="live-location-control">
        <p className="live-location-notice" role="status">{locationNotice}</p>
        <LocationTargetButton locating={locating} onLocate={locate} />
      </div>
      <ul className="legend" aria-label="Street status">
        {roadStatuses.map((status) => <li key={status}><i style={{ background: roadColors[status] }} />{status}</li>)}
      </ul>
    </section>}
  </>;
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
  const [destination, setDestination] = useState<Destination>("map");
  const [activities, setActivities] = useState<ActivitySummary[]>([]);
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

  const loadSession = useCallback(async (token?: string) => {
    pending.current?.abort();
    const controller = new AbortController();
    pending.current = controller;
    const { signal } = controller;
    if (token) setNotice("Connecting…");
    try {
      if (token) await createBrowserSession(token, signal);
      const cityId = await seattleId(signal);
      const areas = await neighborhoodsIn(cityId, signal);
      if (!signal.aborted) {
        setSession({ cityId, areas });
        setDestination(garminResult ? "settings" : "map");
        setActivities([]);
        setNotice("");
      }
    } catch (error) {
      if (!signal.aborted && (token || !(error instanceof SessionRequiredError))) {
        setNotice([garminResult, errorMessage(error)].filter(Boolean).join(" "));
      }
    }
  }, []);

  useEffect(() => {
    if (window.location.pathname === "/") void loadSession();
  }, [loadSession]);

  if (!session) {
    const path = window.location.pathname.replace(/\/$/, "") || "/";
    if (path === "/how-it-works") return <HowItWorksPage />;
    if (path === "/privacy") return <PrivacyPage />;
    return <LandingPage onSignIn={loadSession} notice={notice} accessTitle={accessTitle} />;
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
  const addActivity = (activity: ActivitySummary) => setActivities((current) => [activity, ...current.filter(({ id }) => id !== activity.id)]);

  return <Application
    destination={destination}
    onNavigate={setDestination}
    onDisconnect={() => void signOut()}
    onDeleteAccount={removeAccount}
    garminNotice={garminNotice}
    sessionNotice={sessionNotice}
    areas={session.areas}
    activities={activities}
    map={<WalkMap key="connected" session={session} onAreasChange={updateAreas} onImport={addActivity} />}
  />;
}

createRoot(document.getElementById("root")!).render(<App />);
