import { useEffect, useState } from "react";
import { errorMessage, walkSharingRequest } from "./api";

type Mode = "single_walk" | "past_walks" | "future_walks" | "past_and_future_walks";
type Invite = {
  inviteId: string;
  mode: Mode;
  status: "open" | "pending_confirmation" | "accepted";
  senderDisplayName: string;
  recipientDisplayName?: string;
};
type Connection = {
  connectionId: string;
  displayName: string;
  direction: "sent" | "received";
  autoShareEnabled: boolean;
  autoShareApproved: boolean;
};
type Share = { shareId: string; displayName: string; activityCreatedAt: string };
type Page<T> = { items: T[]; nextCursor?: string };
const modeLabel: Record<Mode, string> = {
  single_walk: "One walk",
  past_walks: "Past walks",
  future_walks: "Future walks",
  past_and_future_walks: "Past and future walks",
};

async function list<T>(path: string, signal: AbortSignal): Promise<T[]> {
  const items: T[] = [];
  let cursor: string | undefined;
  do {
    const suffix: string = cursor ? `${path.includes("?") ? "&" : "?"}cursor=${encodeURIComponent(cursor)}` : "";
    const page: Page<T> = await walkSharingRequest<Page<T>>(path + suffix, "GET", undefined, signal);
    items.push(...page.items);
    cursor = page.nextCursor;
  } while (cursor);
  return items;
}

const fragment = new URLSearchParams(window.location.hash.slice(1));
let walkInvite = fragment.get("walk-invite") ?? "";
if (walkInvite) {
  fragment.delete("walk-invite");
  const rest = fragment.toString();
  window.history.replaceState(null, "", window.location.pathname + window.location.search + (rest ? "#" + rest : ""));
}

export function currentWalkInvite() {
  return walkInvite;
}

function InviteLink({ activityId, onCreated }: { activityId?: string; onCreated?: () => void }) {
  const [mode, setMode] = useState<Mode>(activityId ? "single_walk" : "future_walks");
  const [link, setLink] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);

  async function create() {
    setBusy(true);
    setNotice("");
    setLink("");
    try {
      const result = await walkSharingRequest<{ inviteUrl: string }>("/invites", "POST", {
        mode, activityId,
      });
      setLink(new URL(result.inviteUrl, window.location.origin).href);
      onCreated?.();
    } catch (error) {
      setNotice(errorMessage(error));
    } finally {
      setBusy(false);
    }
  }

  return <form className="walk-sharing-form" onSubmit={(event) => { event.preventDefault(); void create(); }}>
    {!activityId && <label>Walks to share<select value={mode} onChange={(event) => setMode(event.target.value as Mode)}>
      <option value="future_walks">Future walks</option>
      <option value="past_walks">Past walks</option>
      <option value="past_and_future_walks">Past and future walks</option>
    </select></label>}
    <button type="submit" className="button primary" disabled={busy}>Create invite link</button>
    {link && <>
      <label>Private invite link<input readOnly value={link} onFocus={(event) => event.target.select()} /></label>
      <button type="button" className="button" onClick={async () => {
        try { await navigator.clipboard.writeText(link); setNotice("Link copied. Send it by text or email."); }
        catch { setNotice("Select and copy the invite link."); }
      }}>Copy link</button>
    </>}
    {notice && <p role="status">{notice}</p>}
  </form>;
}

function JoinInvite({ token, onClose }: { token: string; onClose: () => void }) {
  const [invite, setInvite] = useState<Invite>();
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    walkSharingRequest<Invite>("/invites/preview", "POST", { token }, controller.signal)
      .then(setInvite).catch((error) => { if (!controller.signal.aborted) setNotice(errorMessage(error)); });
    return () => controller.abort();
  }, [token]);

  async function accept() {
    setBusy(true);
    setNotice("");
    try {
      const result = await walkSharingRequest<Invite>("/invites/accept", "POST", { token });
      setInvite(result);
      onClose();
      setNotice(result.status === "pending_confirmation"
        ? "Invite accepted. The sender will need to confirm your account."
        : "Walk accepted. It now contributes to your shared progress.");
    } catch (error) {
      setNotice(errorMessage(error));
    } finally {
      setBusy(false);
    }
  }

  return <section className="walk-sharing-card">
    <h3>Walk sharing invitation</h3>
    {invite?.status === "open" && <form className="walk-sharing-form" onSubmit={(event) => { event.preventDefault(); void accept(); }}>
      <p>{invite.senderDisplayName} wants to share {modeLabel[invite.mode].toLowerCase()} with you.</p>
      <button className="button primary" disabled={busy}>Accept invite</button>
    </form>}
    {notice && <p role="status">{notice}</p>}
    <button type="button" className="button" onClick={() => { onClose(); setInvite(undefined); setNotice("Invitation closed."); }}>Close invitation</button>
  </section>;
}

export function ShareActivity({ activityId }: { activityId: string }) {
  const [connections, setConnections] = useState<Connection[]>([]);
  const [connectionId, setConnectionId] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    list<Connection>("/connections", controller.signal)
      .then((items) => setConnections(items.filter(({ direction }) => direction === "sent")))
      .catch((error) => { if (!controller.signal.aborted) setNotice(errorMessage(error)); });
    return () => controller.abort();
  }, []);

  return <details className="walk-sharing-card">
    <summary>Share this walk</summary>
    {connections.length > 0 && <form className="walk-sharing-form" onSubmit={async (event) => {
      event.preventDefault();
      setBusy(true);
      try {
        await walkSharingRequest("/shares", "POST", { activityId, connectionId });
        setNotice("Walk shared.");
      } catch (error) { setNotice(errorMessage(error)); }
      finally { setBusy(false); }
    }}>
      <label>Share with<select required value={connectionId} onChange={(event) => setConnectionId(event.target.value)}>
        <option value="">Choose a person</option>
        {connections.map((person) => <option key={person.connectionId} value={person.connectionId}>{person.displayName}</option>)}
      </select></label>
      <button className="button primary" disabled={!connectionId || busy}>Share walk</button>
    </form>}
    <InviteLink key={activityId} activityId={activityId} />
    {notice && <p role="status">{notice}</p>}
  </details>;
}

export function WalkSharingSettings() {
  const [token] = useState(currentWalkInvite);
  const [connections, setConnections] = useState<Connection[]>([]);
  const [invites, setInvites] = useState<Invite[]>([]);
  const [sent, setSent] = useState<Share[]>([]);
  const [received, setReceived] = useState<Share[]>([]);
  const [revision, setRevision] = useState(0);
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const refresh = () => setRevision((value) => value + 1);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    Promise.all([
      list<Connection>("/connections", signal), list<Invite>("/invites", signal),
      list<Share>("/shares?direction=sent", signal), list<Share>("/shares?direction=received", signal),
    ]).then(([people, outgoing, sentShares, receivedShares]) => {
      setConnections(people);
      setInvites(outgoing.filter(({ status }) => status !== "accepted"));
      setSent(sentShares);
      setReceived(receivedShares);
    }).catch((error) => { if (!signal.aborted) setNotice(errorMessage(error)); });
    return () => controller.abort();
  }, [revision]);

  async function act(action: () => Promise<void>, success: string) {
    setBusy(true);
    setNotice("");
    try { await action(); if (success) setNotice(success); refresh(); }
    catch (error) { setNotice(errorMessage(error)); }
    finally { setBusy(false); }
  }
  async function confirmHistory(person: string, future = false) {
    const { eligibleWalkCount } = await walkSharingRequest<{ eligibleWalkCount: number }>("/history-shares/preview");
    return window.confirm(`Share your eligible past walks${future ? " and automatically share future walks" : ""} with ${person}? ${eligibleWalkCount} walks are eligible before excluding walks already shared with this person.`);
  }
  function closeInvite() {
    walkInvite = "";
    refresh();
  }

  return <section className="walk-sharing-card" aria-label="Walk sharing">
    <h2>Walk sharing</h2>
    <p>Shared walks add matched streets to the recipient’s combined progress. Those streets can reveal where you walked.</p>
    {token && <JoinInvite token={token} onClose={closeInvite} />}
    <details>
      <summary>Invite someone</summary>
      <InviteLink onCreated={refresh} />
    </details>
    {invites.length > 0 && <section>
      <h3>Outgoing invites</h3>
      <ul>{invites.map((invite) => <li key={invite.inviteId}>
        <span>{modeLabel[invite.mode]} · {invite.recipientDisplayName ?? "Waiting for acceptance"}</span>
        {invite.status === "pending_confirmation" && <button type="button" className="button" disabled={busy} onClick={() => void act(async () => {
          const name = invite.recipientDisplayName ?? "this person";
          if (invite.mode !== "future_walks" && !await confirmHistory(name, invite.mode === "past_and_future_walks")) return;
          if (invite.mode === "future_walks" && !window.confirm(`Automatically share future walks with ${name}?`)) return;
          await walkSharingRequest(`/invites/${invite.inviteId}/confirm`, "POST");
          setNotice("Sharing confirmed.");
        }, "")}>Confirm</button>}
        <button type="button" className="button" disabled={busy} onClick={() => void act(async () => {
          await walkSharingRequest(`/invites/${invite.inviteId}`, "DELETE");
        }, "Invite cancelled.")}>Cancel invite</button>
      </li>)}</ul>
    </section>}
    {connections.length > 0 && <section>
      <h3>People</h3>
      <ul>{connections.map((person) => {
        const rule = `/connections/${person.connectionId}/auto-share`;
        return <li key={person.connectionId}>
          <span>{person.displayName} · {person.direction === "sent" ? "You share with them" : "Shares with you"}</span>
          {person.direction === "sent" && <>
            <button type="button" className="button" disabled={busy} onClick={() => void act(async () => {
              if (!await confirmHistory(person.displayName)) return;
              const result = await walkSharingRequest<{ newlySharedWalkCount: number }>("/history-shares", "POST", { connectionId: person.connectionId });
              setNotice(`Shared ${result.newlySharedWalkCount} past walks.`);
            }, "")}>Share past walks</button>
            {person.autoShareApproved && <button type="button" className="button" disabled={busy} onClick={() => void act(async () => {
              await walkSharingRequest(rule, "PUT", { enabled: !person.autoShareEnabled });
            }, person.autoShareEnabled ? "Auto-sharing paused." : "Auto-sharing enabled.")}>
              {person.autoShareEnabled ? "Pause auto-sharing" : "Resume auto-sharing"}
            </button>}
            <button type="button" className="button" disabled={busy} aria-label={`Stop sharing with ${person.displayName}`} onClick={() => {
              if (!window.confirm(`Stop sharing with ${person.displayName}? This removes your shared walks from their combined progress and stops future sharing.`)) return;
              void act(async () => {
                await walkSharingRequest(`/connections/${person.connectionId}`, "DELETE");
              }, `Stopped sharing walks with ${person.displayName}.`);
            }}>Stop sharing</button>
          </>}
          {person.direction === "received" && person.autoShareApproved && <button type="button" className="button" disabled={busy}
            onClick={() => void act(async () => { await walkSharingRequest(rule, "DELETE"); }, "Future walks turned off.")}>Stop receiving future walks</button>}
        </li>;
      })}</ul>
    </section>}
    {(["Sent", "Received"] as const).map((label) => {
      const shares = label === "Sent" ? sent : received;
      return shares.length > 0 && <details key={label}>
        <summary>{label} walks ({shares.length})</summary>
        <ul>{shares.map((share) => <li key={share.shareId}>
          <span>{share.displayName} · {new Date(share.activityCreatedAt).toLocaleString()}</span>
          <button type="button" className="button" disabled={busy} onClick={() => void act(async () => {
            await walkSharingRequest(`/shares/${share.shareId}`, "DELETE");
          }, "Walk share removed.")}>Remove share</button>
        </li>)}</ul>
      </details>;
    })}
    {notice && <p role="status">{notice}</p>}
  </section>;
}
