import { useEffect, useRef, useState } from "react";
import { errorMessage } from "./api";

type GoogleIdentity = {
  initialize(options: { client_id: string; callback: (result: { credential: string }) => void }): void;
  renderButton(element: HTMLElement, options: { theme: "outline"; size: "large" }): void;
};

declare global {
  interface Window {
    google?: { accounts: { id: GoogleIdentity } };
  }
}

export function GoogleSignIn({ onSignIn }: { onSignIn: (credential: string) => void }) {
  const container = useRef<HTMLDivElement>(null);
  const [notice, setNotice] = useState("Loading sign-in…");

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let script: HTMLScriptElement | undefined;
    const button = container.current!;

    function render(clientId: string) {
      if (signal.aborted) return;
      const identity = window.google?.accounts.id;
      if (!identity) {
        setNotice("Google Sign-In could not load. Refresh to try again.");
        return;
      }
      identity.initialize({
        client_id: clientId,
        callback: ({ credential }) => {
          if (!signal.aborted) onSignIn(credential);
        },
      });
      identity.renderButton(button, { theme: "outline", size: "large" });
      setNotice("");
    }

    async function setup() {
      try {
        const response = await fetch("/config.json", { signal, cache: "no-store" });
        if (!response.ok) throw new Error("Could not load sign-in settings. Refresh to try again.");
        const { googleClientId } = await response.json();
        if (signal.aborted) return;
        if (typeof googleClientId !== "string" || !googleClientId) {
          setNotice("Google Sign-In is unavailable. Set the Google OAuth client ID to connect.");
          return;
        }
        if (window.google?.accounts.id) {
          render(googleClientId);
          return;
        }
        script = document.createElement("script");
        script.src = "https://accounts.google.com/gsi/client";
        script.async = true;
        script.onload = () => render(googleClientId);
        script.onerror = () => setNotice("Google Sign-In could not load. Refresh to try again.");
        document.head.append(script);
      } catch (error) {
        if (!signal.aborted) setNotice(errorMessage(error));
      }
    }

    void setup();
    return () => {
      controller.abort();
      script?.remove();
      button.replaceChildren();
    };
  }, [onSignIn]);

  return <>
    <div ref={container} />
    <p className="notice" role="status">{notice}</p>
  </>;
}
