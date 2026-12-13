import { Explore } from "@/components/Explore";

function Logo() {
  return (
    <svg width="30" height="32" viewBox="0 0 32 34" aria-hidden="true">
      <defs>
        <linearGradient id="sfq0" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor="#B9A9FF" /><stop offset=".55" stopColor="#836EF9" /><stop offset="1" stopColor="#5B3DE6" />
        </linearGradient>
      </defs>
      <path d="M16 1.6 L29.6 8.8 V25.2 L16 32.4 L2.4 25.2 V8.8 Z" fill="url(#sfq0)" stroke="url(#sfq0)" strokeWidth="2.4" strokeLinejoin="round" />
      <path d="M9.5 9.4 L33 17.6" stroke="#0B0712" strokeWidth="3.6" strokeLinecap="round" />
      <path d="M-1 16.4 L22.5 24.6" stroke="#0B0712" strokeWidth="3.6" strokeLinecap="round" />
      <path d="M5.5 8.2 L16 2.9" stroke="#fff" strokeOpacity=".4" strokeWidth="1.2" strokeLinecap="round" />
    </svg>
  );
}

export default function Page() {
  return (
    <div className="sf-shell">
      <aside className="sf-side">
        <a href="/" className="sf-brand"><Logo />Safliq</a>
        <nav className="sf-nav">
          <a className="on" href="/">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="#A897FF" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true"><circle cx="11" cy="11" r="7" /><path d="M20 20l-4-4" /></svg>
            Explore
          </a>
          {/* Positions, Vault and Calibration screens arrive in M5. */}
          {["Positions", "Vault", "Calibration"].map((n) => (
            <span key={n} className="soon" title="Coming in M5">{n}<i>soon</i></span>
          ))}
        </nav>
      </aside>
      <main className="sf-main">
        <Explore />
      </main>
    </div>
  );
}
