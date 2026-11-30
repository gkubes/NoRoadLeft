import type { RefObject, ReactNode } from "react";
import { GoogleSignIn } from "./GoogleSignIn";

function Brand() {
  return <a className="public-brand" href="/" aria-label="No Road Left home">
    <img src="/brand-mark.svg" alt="" />
    <span>No Road Left</span>
  </a>;
}

function PublicHeader({ inverse = false }: { inverse?: boolean }) {
  return <header className={`public-header${inverse ? " inverse" : ""}`}>
    <Brand />
    <nav aria-label="Public navigation">
      <a href="/how-it-works">How it works</a>
      <a href="/privacy">Privacy</a>
      <a className="public-sign-in" href="/#sign-in">Sign in</a>
    </nav>
  </header>;
}

function PublicFooter() {
  return <footer className="public-footer">
    <Brand />
    <nav aria-label="Footer navigation">
      <a href="/">Home</a>
      <a href="/how-it-works">How it works</a>
      <a href="/privacy">Privacy</a>
    </nav>
    <small>© No Road Left</small>
  </footer>;
}

function AnimatedStreetField() {
  const nodes = [[170, 505], [355, 516], [548, 535], [735, 450]];
  return <div className="street-field" aria-hidden="true">
    <svg viewBox="0 0 900 900" fill="none" preserveAspectRatio="xMidYMid slice">
      <g className="street-lines major">
        <path d="M92 -30 215 930" /><path d="M300 -40 355 930" /><path d="M520 -40 460 930" />
        <path d="M755 -20 570 930" /><path d="M-30 128 930 300" /><path d="M-40 342 930 390" />
        <path d="M-30 560 930 500" /><path d="M-30 760 930 620" /><path d="M30 850 820 -20" />
        <path d="M180 930 930 120" /><path d="M-20 640 580 -20" />
      </g>
      <g className="street-lines minor">
        <path d="M150 -20 815 930" /><path d="M-40 210 930 770" />
        <path d="M-20 430 720 930" /><path d="M390 -20 930 460" />
      </g>
      <path className="animated-route" d="M75 525 C185 470 260 590 365 510 C465 435 540 560 650 485 C735 428 800 465 890 390" />
      {nodes.map(([cx, cy], index) => <circle key={cx} className={`route-node node-${index + 1}`} cx={cx} cy={cy} r="8" />)}
    </svg>
  </div>;
}

const homeSteps = [
  ["01", "Import", "Garmin, GPX, or phone GPS"],
  ["02", "Match", "Routes become street coverage"],
  ["03", "Explore", "Find the next unfinished block"],
];

export function LandingPage({
  onSignIn,
  notice,
  accessTitle,
}: {
  onSignIn: (credential: string) => void;
  notice: string;
  accessTitle: RefObject<HTMLHeadingElement | null>;
}) {
  return <main className="landing-page">
    <AnimatedStreetField />
    <PublicHeader inverse />
    <h2 className="visually-hidden" tabIndex={-1} ref={accessTitle}>Open your map</h2>
    <section className="landing-hero" aria-labelledby="landing-title">
      <div className="landing-tag">Seattle / 53 neighborhoods</div>
      <h1 id="landing-title">Walk every street.<br />Leave no road behind.</h1>
      <p>Import your walks, runs, and dog walks. No Road Left turns every outing into visible progress across Seattle.</p>
      <div className="landing-actions" id="sign-in">
        <div className="google-sign-in">
          <GoogleSignIn onSignIn={onSignIn} />
        </div>
        <a className="how-link" href="/how-it-works">See how it works</a>
      </div>
      <p className="landing-notice" role="status">{notice}</p>
      <p className="landing-consent">By continuing, you acknowledge the <a href="/privacy">Privacy Policy</a>.</p>
    </section>
    <section className="landing-steps" aria-label="How No Road Left works">
      {homeSteps.map(([number, title, copy]) => <article key={number}>
        <strong>{number} / {title}</strong>
        <span>{copy}</span>
      </article>)}
    </section>
  </main>;
}

const stages = [
  {
    number: "01",
    title: "Import the outing",
    kicker: "Garmin / GPX / phone GPS",
    copy: "Bring in a walk, run, or dog walk. Duplicate activities are detected so the same route does not count twice.",
    points: ["Choose the activity type", "Review source and distance", "Keep precise tracks private"],
  },
  {
    number: "02",
    title: "Match it to the street grid",
    kicker: "GPS → street segments",
    copy: "No Road Left compares the route with nearby walkable roads and determines which segments were completed or partially covered.",
    points: ["Account for noisy GPS", "Share one street model", "Flag uncertain matches"],
  },
  {
    number: "03",
    title: "Explore what remains",
    kicker: "Progress → next outing",
    copy: "Coverage accumulates across activities, making unfinished blocks visible and helping you plan exploration-weighted loops.",
    points: ["Track neighborhood completion", "Find unexplored clusters", "Export routes for Garmin"],
  },
];

export function HowItWorksPage() {
  return <div className="public-page">
    <PublicHeader />
    <main>
      <section className="how-intro">
        <div>
          <p className="eyebrow">How it works / field guide</p>
          <h1>Your route becomes a map of what you’ve explored.</h1>
        </div>
        <p>No Road Left uses one shared street graph for matching activities, measuring completion, and planning the next outing.</p>
      </section>
      <section className="how-stages">
        {stages.map((stage) => <article key={stage.number}>
          <div className="stage-number">Step {stage.number}</div>
          <div className="stage-copy">
            <p className="eyebrow">{stage.kicker}</p>
            <h2>{stage.title}</h2>
            <p>{stage.copy}</p>
          </div>
          <ul>{stage.points.map((point) => <li key={point}>{point}</li>)}</ul>
        </article>)}
      </section>
      <section className="privacy-callout">
        <div>
          <p className="eyebrow">Privacy by default</p>
          <h2>Your exact routes stay private.</h2>
          <p>No Road Left uses activity tracks to calculate coverage. The public experience does not expose the precise route behind that progress.</p>
        </div>
        <a href="/privacy">Read the privacy policy</a>
      </section>
      <section className="public-cta">
        <h2>Ready to see Seattle differently?</h2>
        <a href="/#sign-in">Start exploring</a>
      </section>
    </main>
    <PublicFooter />
  </div>;
}

const privacySections: Array<[string, ReactNode]> = [
  ["1. Information we collect", <><p>Depending on the features you use, No Road Left may collect:</p><ul><li><strong>Account information</strong>, such as your name, email address, account identifier, and authentication details supplied by a sign-in provider.</li><li><strong>Location and activity information</strong>, including GPS coordinates, timestamps, distance, route geometry, activity type, and files you upload.</li><li><strong>Connected-service information</strong>, including authorization tokens and activity metadata when you connect a service such as Garmin.</li><li><strong>Technical information</strong>, such as device, browser, IP address, request logs, and error reports needed to operate the service.</li></ul></>],
  ["2. How we use information", <p>We use information to import or record activities, match routes to street segments, calculate exploration progress, prevent duplicate imports, suggest routes, synchronize connected accounts, troubleshoot errors, and protect the service from abuse.</p>],
  ["3. Location data", <p>Precise location data is sensitive. No Road Left processes it only to provide exploration and routing features requested by you. Your precise activity tracks are private by default.</p>],
  ["4. Connected accounts", <p>If you connect a third-party account, that provider may share activity data with No Road Left according to the permissions you approve. The provider’s privacy policy governs its collection and use of information.</p>],
  ["5. When we share information", <p>When you share a walk, your recipient can see your Google display name and when you imported it. The matched streets contribute to their combined exploration progress and may reveal where you walked. You can remove a share or turn off future sharing in Settings. We may share information with infrastructure, authentication, mapping, monitoring, and connected-service providers that help operate No Road Left. We do not sell personal information or share it for cross-context behavioral advertising.</p>],
  ["6. Data retention and deletion", <p>We retain information for as long as needed to provide the service, maintain accurate exploration progress, comply with legal obligations, and resolve security or operational issues. You may request deletion of your account and associated live application data.</p>],
  ["7. Security", <p>We use reasonable administrative and technical safeguards designed to protect personal information. No system is completely secure, so we cannot guarantee absolute security.</p>],
  ["8. Your choices", <p>You may control location permissions through your device, disconnect linked services, choose which activities to import, or request correction or deletion. Disabling access may prevent related features from working.</p>],
  ["9. Children’s privacy", <p>No Road Left is not directed to children under 13, and we do not knowingly collect personal information from children under 13.</p>],
  ["10. Changes to this policy", <p>We may update this policy as the product changes. We will post the revised policy at this URL and update the date below.</p>],
  ["11. Contact", <p>For privacy questions or requests, email <a href="mailto:privacy@noroadleft.com">privacy@noroadleft.com</a>.</p>],
];

export function PrivacyPage() {
  return <div className="public-page">
    <PublicHeader />
    <main>
      <header className="privacy-intro">
        <p className="eyebrow">No Road Left / privacy</p>
        <h1>Privacy Policy</h1>
        <p>Last updated: November 28, 2026</p>
      </header>
      <article className="privacy-policy">
        <div className="policy-summary">No Road Left uses location and activity data to calculate which streets you have explored. We do not sell your personal information or publish your precise routes.</div>
        {privacySections.map(([title, content]) => <section key={title}><h2>{title}</h2>{content}</section>)}
      </article>
    </main>
    <PublicFooter />
  </div>;
}
