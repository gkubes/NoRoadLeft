import { useEffect, useRef, useState } from "react";
import { errorMessage, garminStatus, startGarminLink, disconnectGarmin } from "./api";

const returnSessionKey = "noroadleft.garmin-return-session";
const returnLifetimeMs = 10 * 60 * 1000;

export function GarminLink({ token, returnNotice }: { token: string; returnNotice: string }) {
  const [status, setStatus] = useState<{ available: boolean; linked: boolean }>();
  const [notice, setNotice] = useState(returnNotice);
  const [busy, setBusy] = useState(false);
  const pending = useRef<AbortController | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    void garminStatus(token, controller.signal)
      .then((result) => { if (!controller.signal.aborted) setStatus(result); })
      .catch((error) => { if (!controller.signal.aborted) setNotice(errorMessage(error)); });
    return () => {
      controller.abort();
      pending.current?.abort();
    };
  }, [token]);

  async function changeLink() {
    if (!status?.available || busy) return;
    const controller = new AbortController();
    pending.current = controller;
    setBusy(true);
    setNotice("");
    try {
      if (status.linked) {
        setStatus(await disconnectGarmin(token, controller.signal));
      } else {
        const { url } = await startGarminLink(token, controller.signal);
        if (!controller.signal.aborted) {
          const state = new URL(url).searchParams.get("state");
          if (state) {
            try {
              sessionStorage.setItem(returnSessionKey, JSON.stringify({ token, expires: Date.now() + returnLifetimeMs }));
            } catch {
              // The OAuth flow can still complete when browser storage is unavailable.
            }
          }
          window.location.assign(url);
        }
      }
    } catch (error) {
      if (!controller.signal.aborted) setNotice(errorMessage(error));
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  return <article>
    <div className="connection-icon">GC</div>
    <div>
      <h3>Garmin Connect</h3>
      <p>{status ? (status.linked ? "Connected" : status.available ? "Link your Garmin account" : "Account linking unavailable") : notice ? "Cannot check connection" : "Checking connection…"}</p>
      {notice && <p role="status">{notice}</p>}
    </div>
    {status?.available && <button className="button secondary garmin-link-action" type="button" disabled={busy}
      onClick={() => void changeLink()}>{status.linked ? "Disconnect Garmin" : "Connect Garmin"}</button>}
  </article>;
}

const results = new Map([
  ["linked", "Garmin is connected."],
  ["canceled", "Garmin linking was canceled."],
  ["permission", "To link Garmin, allow activity sharing on the Garmin consent screen."],
  ["conflict", "A Garmin account is already linked. Disconnect the existing link before trying again."],
  ["failed", "Couldn’t connect Garmin. Try connecting again."],
]);

export function takeGarminResult(): { notice: string; token?: string } {
  const url = new URL(window.location.href);
  const result = url.searchParams.get("garmin");
  let pending: string | null = null;
  try {
    pending = sessionStorage.getItem(returnSessionKey);
    sessionStorage.removeItem(returnSessionKey);
  } catch {
    // Sign in normally if browser storage is unavailable.
  }
  if (!result) return { notice: "" };
  url.searchParams.delete("garmin");
  window.history.replaceState(null, "", url);
  const notice = results.get(result) ?? "";
  if (!pending || !notice) return { notice };
  try {
    const { token, expires } = JSON.parse(pending);
    if (typeof token === "string" && typeof expires === "number" && expires > Date.now()) {
      return { notice, token };
    }
  } catch {
    // Ignore malformed tab storage.
  }
  return { notice };
}
