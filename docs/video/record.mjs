// Records the Safliq demo, one webm per narration segment, driving the real
// app on devnet. Captions, a visible cursor and title tooltips are drawn by
// an injected overlay (headless screencasts show none of them natively).
import puppeteer from "puppeteer-core";
import fs from "node:fs";
import { execFileSync } from "node:child_process";

const DIR = "/private/tmp/claude-501/s/176905284166/scratchpad/pp/video/";
const APP = "http://localhost:3000/";
const API = "http://localhost:8080";
const ENABLE_POOL = process.env.ENABLE_POOL ?? "CGYimoYQUVTpcQ8bpsag2nyHdUHEJnxvr2XDtyRb5SBN";
const REPLAY = "H3ET4XxhUYyYyxPnuEWqrwfLTDYbUAGL6YC1YdsHXtQj";
const ONLY = process.env.ONLY ? process.env.ONLY.split(",") : null;
const narr = JSON.parse(fs.readFileSync(DIR + "narration.json", "utf8"));
const dur = (id) => Number(execFileSync("ffprobe", ["-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", DIR + id + ".aiff"]).toString());

const b = await puppeteer.launch({ executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: "new",
  userDataDir: "/private/tmp/claude-501/s/176905284166/scratchpad/chrome2", defaultViewport: { width: 1440, height: 900 } });
const p = await b.newPage();
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const log = (...a) => console.log(new Date().toISOString().slice(11, 19), ...a);

const OVERLAY = () => {
  if (window.__sfov) return;
  window.__sfov = true;
  const add = () => {
    const st = document.createElement("style");
    st.textContent = `#sfcap{position:fixed;left:50%;bottom:28px;transform:translateX(-50%);max-width:1040px;padding:12px 22px;border-radius:14px;background:rgba(8,5,18,.86);border:1px solid #3a2c70;color:#f2f0fa;font:500 17px/1.45 Satoshi,system-ui,sans-serif;text-align:center;z-index:2147483646;pointer-events:none;transition:opacity .3s}
#sfcur{position:fixed;width:18px;height:18px;margin:-3px 0 0 -3px;z-index:2147483647;pointer-events:none;transition:transform .08s}
#sfcur svg{filter:drop-shadow(0 1px 2px rgba(0,0,0,.6))}
#sfcur.down{transform:scale(.85)}
#sftip{position:fixed;max-width:460px;padding:8px 12px;border-radius:10px;background:#1b1433;border:1px solid #4b3a8f;color:#dcd6f5;font:400 12.5px/1.4 Satoshi,system-ui,sans-serif;z-index:2147483645;pointer-events:none;display:none;white-space:pre-wrap;word-break:break-all}`;
    document.head.appendChild(st);
    const cap = document.createElement("div"); cap.id = "sfcap"; cap.style.opacity = "0"; document.body.appendChild(cap);
    const cur = document.createElement("div"); cur.id = "sfcur";
    cur.innerHTML = '<svg width="22" height="22" viewBox="0 0 24 24"><path d="M4 2l15 9-6.5 1.5L16 20l-3 1.5-3.4-7.3L4 19z" fill="#fff" stroke="#111" stroke-width="1.3" stroke-linejoin="round"/></svg>';
    cur.style.left = "720px"; cur.style.top = "450px"; document.body.appendChild(cur);
    const tip = document.createElement("div"); tip.id = "sftip"; document.body.appendChild(tip);
    let held = null;
    document.addEventListener("mousemove", (e) => {
      cur.style.left = e.clientX + "px"; cur.style.top = e.clientY + "px";
      let el = e.target, t = null;
      while (el && el !== document.body) {
        if (el.getAttribute && (el.getAttribute("title") || el.dataset.sftitle)) { t = el; break; }
        el = el.parentElement;
      }
      if (t && t.getAttribute("title")) { t.dataset.sftitle = t.getAttribute("title"); t.removeAttribute("title"); }
      if (t) {
        held = t; tip.textContent = t.dataset.sftitle.split("\n").map((l) => (l.length > 100 ? l.slice(0, 97) + "…" : l)).join("\n"); tip.style.display = "block";
        const w = tip.offsetWidth, h = tip.offsetHeight;
        tip.style.left = Math.max(12, Math.min(e.clientX + 16, innerWidth - w - 16)) + "px";
        tip.style.top = (e.clientY + 22 + h > innerHeight - 130 ? e.clientY - h - 14 : e.clientY + 22) + "px";
      }
      else { held = null; tip.style.display = "none"; }
    }, true);
    document.addEventListener("mousedown", () => cur.classList.add("down"), true);
    document.addEventListener("mouseup", () => cur.classList.remove("down"), true);
    void held;
  };
  if (document.body) add(); else document.addEventListener("DOMContentLoaded", add);
};
await p.evaluateOnNewDocument(OVERLAY);

let mx = 720, my = 450;
async function moveTo(x, y, steps = 25) { await p.mouse.move(x, y, { steps }); mx = x; my = y; }
async function boxOf(fn, arg) {
  const h = await p.waitForFunction(fn, { timeout: 60000 }, arg);
  const el = h.asElement();
  await el.evaluate((e) => e.scrollIntoView({ block: "center", behavior: "instant" }));
  await sleep(150);
  const bb = await el.boundingBox();
  return { el, x: bb.x + bb.width / 2, y: bb.y + bb.height / 2 };
}
const byText = (sel, text) => boxOf(([s, t]) => [...document.querySelectorAll(s)].find((e) => e.textContent.trim().startsWith(t) && !e.disabled && e.offsetParent), [sel, text]);
const bySel = (sel) => boxOf((s) => [...document.querySelectorAll(s)].find((e) => e.offsetParent), sel);
// Moves the visible cursor onto the element found at click time, then
// clicks it in the page (a mouse click can miss when a re-quote shifts the layout).
async function press(sel, text) {
  const t = text ? await byText(sel, text) : await bySel(sel);
  await moveTo(t.x, t.y);
  await sleep(250);
  await p.evaluate(([s, x]) => {
    const el = [...document.querySelectorAll(s)].find((e) => (!x || e.textContent.trim().startsWith(x)) && !e.disabled && e.offsetParent);
    el?.click();
  }, [sel, text ?? ""]);
  await sleep(300);
}
async function click(target) { await moveTo(target.x, target.y); await sleep(250); await p.mouse.down(); await sleep(90); await p.mouse.up(); await sleep(300); }
async function hover(target, ms = 1800) { await moveTo(target.x, target.y); await sleep(ms); }
const waitText = (t, ms = 90000) => p.waitForFunction((x) => document.body.innerText.includes(x), { timeout: ms }, t);
async function waitAdded(ms = 120000) {
  const t0 = Date.now();
  while (Date.now() - t0 < ms) {
    const st = await p.evaluate(() => [...document.querySelectorAll(".sf-btn")].map((x) => x.textContent).join("|"));
    const toasts = await p.evaluate(() => [...document.querySelectorAll(".sf-toast")].map((x) => x.innerText.replace(/\n/g, " ").slice(0, 400)).join(" || "));
    if (toasts.includes("failed")) log("toast", toasts);
    if (st.includes("View position")) { log("added after", ((Date.now() - t0) / 1000).toFixed(1) + "s"); return; }
    await sleep(700);
  }
  log("add not confirmed in time");
}
async function caption(text) {
  await p.evaluate((t) => { const c = document.getElementById("sfcap"); if (c) { c.textContent = t; c.style.opacity = t ? "1" : "0"; } }, text);
}
async function go(hash, wait = 6000) { await p.goto(APP + hash, { waitUntil: "networkidle2" }); await p.evaluate(OVERLAY); await sleep(wait); await p.mouse.move(mx, my); }
async function setInput(sel, v) {
  await p.evaluate(([s, v]) => { const el = document.querySelector(s); const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set; set.call(el, v); el.dispatchEvent(new Event("input", { bubbles: true })); }, [sel, String(v)]);
}
async function typeIn(sel, text) { const t = await bySel(sel); await click(t); await p.keyboard.type(text, { delay: 70 }); }

// One segment: screencast while the actions run, at least as long as the
// narration (+0.6 s). The caption is the narration text.
async function seg(id, actions) {
  if (ONLY && !ONLY.includes(id)) return;
  const n = narr.find((x) => x.id === id);
  const need = (dur(id) + 0.6) * 1000;
  await p.evaluate(OVERLAY);
  const rec = await p.screencast({ path: DIR + id + ".webm" });
  const t0 = Date.now();
  await caption(n.text);
  try { await actions(); } catch (e) { log("segment", id, "action error", e.message); }
  const left = need - (Date.now() - t0);
  if (left > 0) await sleep(left);
  await caption("");
  await sleep(300);
  await rec.stop();
  log("recorded", id, ((Date.now() - t0) / 1000).toFixed(1) + "s");
}

// ---- prep (not recorded): page up, wallet connected, tUSDC in the wallet
await go("#/explore", 9000);
const bal = await p.evaluate(() => document.querySelector(".sf-chip.btn")?.getAttribute("title") ?? "");
log("faucet chip", bal);
// Warm the caches of the tabs shown on camera.
for (const t of ["Protectable", "Blocked", "All"]) {
  await p.evaluate((t) => [...document.querySelectorAll(".sf-tabs button")].find((b) => b.textContent.trim().startsWith(t))?.click(), t);
  await p.waitForFunction(() => document.querySelectorAll(".sf-grid > article").length > 0, { timeout: 120000 }).catch(() => {});
  await sleep(3000);
}
if (!process.env.NOFAUCET) {
  await p.evaluate(() => document.querySelector(".sf-chip.btn")?.click());
  await sleep(12000);
}

await seg("01-explore", async () => {
  await sleep(1200);
  const card = await bySel(".sf-grid > article");
  await moveTo(card.x, card.y - 40);
  await sleep(1200);
  const num = await boxOf(() => [...document.querySelectorAll(".sf-grid [title], .sf-grid [data-sftitle]")].find((e) => (e.getAttribute("title") || e.dataset.sftitle || "").includes("/onchain")));
  await hover(num, 3500);
  await p.mouse.wheel({ deltaY: 500 });
  await sleep(2500);
  await p.mouse.wheel({ deltaY: 500 });
  await sleep(2500);
  await p.mouse.wheel({ deltaY: -1000 });
});

await seg("02-tabs", async () => {
  await click(await byText(".sf-tabs button", "Protectable"));
  await sleep(1800);
  await click(await byText(".sf-tabs button", "Blocked"));
  await p.waitForFunction(() => document.querySelectorAll(".sf-grid > article").length > 0, { timeout: 30000 }).catch(() => {});
  await sleep(1200);
  const r = await boxOf(() => [...document.querySelectorAll(".sf-grid *")].find((e) => /freeze|transfer|honeypot/i.test(e.textContent) && e.children.length === 0));
  await hover(r, 1500);
  await click(await byText(".sf-tabs button", "All"));
});

await go("#/predict", 8000);
await seg("03-predict", async () => {
  await sleep(1500);
  const row = await boxOf(() => document.querySelectorAll(".sf-rng:not(.head)")[3]);
  await moveTo(row.x - 150, row.y);
  await sleep(250);
  await p.evaluate(() => document.querySelectorAll(".sf-rng:not(.head)")[3].click());
  await sleep(800);
  const stake = await bySel("#stake");
  await click(stake);
  await setInput("#stake", 10);
  await sleep(600);
  await press("button.sf-btn", "Place");
  await sleep(6000);
  const bot = await bySel(".sf-rng .sf-bot");
  await hover(bot, 2000);
});

await seg("04-newtoken", async () => {
  await p.evaluate(() => window.scrollTo({ top: 0, behavior: "instant" }));
  await typeIn(".sf-checkbar input", "BEAT");
  await click(await byText(".sf-checkbar button", "Check"));
  await waitText("Not eligible", 30000).catch(() => {});
  await sleep(2500);
  await setInput(".sf-checkbar input", "");
  await typeIn(".sf-checkbar input", "BROK");
  await click(await byText(".sf-checkbar button", "Check"));
  await waitText("Eligible", 30000).catch(() => {});
  await sleep(1500);
  const open = await byText(".sf-ckres button", "Open").catch(() => null);
  if (open) await click(open);
  await sleep(1500);
  await p.mouse.wheel({ deltaY: 320 });
});

await go(`#/plan/${ENABLE_POOL}`, 9000);
await seg("05-enable", async () => {
  await sleep(1500);
  await click(await byText("button", "Enable on devnet"));
  await waitText("Setting up on devnet", 30000).catch(() => {});
  await sleep(2500);
});
// Off camera: wait for the devnet mirror.
if (!ONLY || ONLY.includes("06-add")) {
  for (let i = 0; i < 60; i++) {
    const j = await (await fetch(`${API}/api/lp/enable?pool=${ENABLE_POOL}`)).text();
    if (j.includes('"state":"done"')) break;
    if (j.includes('"state":"error"')) { log("enable error", j.slice(0, 300)); break; }
    await sleep(5000);
  }
  log("enable done");
}

await go(`#/plan/${ENABLE_POOL}`, 9000);
await seg("06-add", async () => {
  await setInput("#amt", 100);
  await sleep(3000);
  await press("button.sf-btn", "Add");
  await waitAdded();
  await sleep(1500);
});

// Off camera: start the replay, then buy cover within its first minutes.
if (!ONLY || ONLY.includes("07-replay")) {
  await fetch(`${API}/api/demo/replay`, { method: "POST" });
  await sleep(3000);
}
await go(`#/plan/${REPLAY}`, 10000);
await seg("07-replay", async () => {
  const tag = await bySel(".sf-replaytag");
  await hover(tag, 3500);
  const slider = await bySel('input[aria-label="Share of your loss paid"]');
  const bb = await slider.el.boundingBox();
  await moveTo(bb.x + bb.width * 0.95, bb.y + bb.height / 2);
  await p.mouse.down();
  await moveTo(bb.x + bb.width * 0.5, bb.y + bb.height / 2, 30);
  await moveTo(bb.x + bb.width, bb.y + bb.height / 2, 30);
  await p.mouse.up();
  await sleep(3000);
  await press("button.sf-btn", "Add");
  await waitAdded();
  await sleep(1000);
});

await go("#/positions", 9000);
await seg("08-positions", async () => {
  const ring = await bySel(".sf-ring, .sf-hero");
  await hover(ring, 2500);
  await p.mouse.wheel({ deltaY: 700 });
  await sleep(1500);
  const paid = await boxOf(() => [...document.querySelectorAll("*")].find((e) => e.textContent.trim() === "+$3.48"));
  await hover(paid, 3000);
});

await go("#/vault", 8000);
await seg("09-vault", async () => {
  const k = await bySel(".sf-kpis > *");
  await hover(k, 2000);
  const locked = await byText(".sf-kpis *", "Locked");
  await hover(locked, 2000);
  await p.mouse.wheel({ deltaY: 300 });
  await sleep(1500);
});

await go("#/calibration", 8000);
await seg("10-calibration", async () => {
  await sleep(1500);
  await p.mouse.wheel({ deltaY: 350 });
  await sleep(2500);
  await p.mouse.wheel({ deltaY: 350 });
});

await go("#/explore", 7000);
await seg("11-end", async () => {
  await p.evaluate(() => {
    const d = document.createElement("div");
    d.style.cssText = "position:fixed;inset:0;z-index:2147483640;background:radial-gradient(circle at 50% 45%,#1a1238,#07050f 70%);display:flex;flex-direction:column;align-items:center;justify-content:center;gap:18px;color:#f2f0fa;font-family:Satoshi,system-ui,sans-serif;opacity:0;transition:opacity .8s";
    d.innerHTML = '<div style="font-size:72px;font-weight:700;letter-spacing:-0.03em">Safliq</div><div style="font-size:22px;color:#c9beff">Predict · LP · Cover on Meteora DLMM</div><div style="font-size:16px;color:#8f89ad;margin-top:24px">Data by CoinGecko · Solana devnet</div>';
    document.body.appendChild(d);
    requestAnimationFrame(() => (d.style.opacity = "1"));
  });
  await sleep(3000);
});

await b.close();
log("done");
