// Talks to the Go API with fetch() and redraws the page. No framework needed.

const $ = (sel) => document.querySelector(sel);
const money = (cents) =>
  (cents < 0 ? "-" : "") + "$" + (Math.abs(cents) / 100).toLocaleString("en-CA", { minimumFractionDigits: 2 });
// Escape text before putting it into HTML, so a bank name like "<script>" can't run code.
const esc = (s) => String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
const toCents = (dollars) => Math.round(parseFloat(dollars || "0") * 100);

async function api(method, path, body, extraHeaders = {}) {
  const res = await fetch(path, {
    method,
    headers: { "Content-Type": "application/json", ...extraHeaders },
    body: body ? JSON.stringify(body) : undefined,
  });
  if (res.status === 204) return null;
  if (res.status === 401 && path.startsWith("/api/") && !["/api/login", "/api/signup"].includes(path)) {
    showAuth(); // session expired or logged out: back to the login screen
    throw new Error("Please log in.");
  }
  const data = await res.json();
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

function showError(err) {
  $("#error").textContent = err ? err.message : "";
}

// ---------- room cards ----------

function card(type, room, used, total, lines) {
  const over = room < 0;
  const pct = total > 0 ? Math.min(100, (used / total) * 100) : 0;
  return `
    <div class="card">
      <div class="type">${type}</div>
      <div class="room ${over ? "over" : ""}">${over ? "Over by " + money(-room) : money(room) + " left"}</div>
      <div class="bar"><span class="${over ? "over" : ""}" style="width:${pct}%"></span></div>
      <div class="detail">${lines.join("<br>")}</div>
    </div>`;
}

async function loadSummary() {
  let s;
  try {
    s = await api("GET", "/api/summary");
  } catch (e) {
    $("#room").innerHTML = `<div class="card"><div class="detail">${esc(e.message)}</div></div>`;
    return;
  }
  const t = s.tfsa, f = s.fhsa, r = s.rrsp;
  const tfsaTotal = t.totalLimits + t.withdrawalsBack;
  $("#room").innerHTML =
    card("TFSA", t.room, t.contributions, tfsaTotal, [
      `Total room earned: ${money(tfsaTotal)}`,
      `Deposited (all banks): ${money(t.contributions)}`,
      t.withdrawalsBack ? `Withdrawals given back: ${money(t.withdrawalsBack)}` : "",
    ]) +
    card("FHSA", f.remaining, f.contributions, f.room, [
      `${s.year} room: ${money(f.room)}`,
      `Carried forward: ${money(f.carryForward)}`,
      `Lifetime used: ${money(f.lifetimeUsed)} of $40,000.00`,
    ]) +
    card("RRSP", r.remaining, r.contributions, r.limitFromNOA, [
      `Limit from your NOA: ${money(r.limitFromNOA)}`,
      `Deposited in ${s.year}: ${money(r.contributions)}`,
      r.penalized ? `<b>Penalty zone: ${money(r.penalized)} over the $2,000 buffer</b>` : "$2,000 over-contribution buffer",
    ]);
}

// ---------- profile ----------

async function loadProfile() {
  const p = await api("GET", "/api/profile");
  const f = $("#profile-form");
  if (p.birthYear) f.birthYear.value = p.birthYear;
  if (p.fhsaOpenedYear) f.fhsaOpenedYear.value = p.fhsaOpenedYear;
  f.rrspLimit.value = (p.rrspLimitNoaCents / 100).toFixed(2);
}

$("#profile-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  try {
    await api("PUT", "/api/profile", {
      birthYear: parseInt(f.birthYear.value),
      fhsaOpenedYear: parseInt(f.fhsaOpenedYear.value) || 0,
      rrspLimitNoaCents: toCents(f.rrspLimit.value),
    });
    showError();
    refresh();
  } catch (err) { showError(err); }
});

// ---------- accounts ----------

let accounts = [];

async function loadAccounts() {
  accounts = await api("GET", "/api/accounts");
  $("#accounts").innerHTML = accounts.map((a) => `<li class="chip">${a.type} · ${esc(a.institution)}</li>`).join("");
  $("#txn-form").accountId.innerHTML = accounts
    .map((a) => `<option value="${a.id}">${a.type} · ${esc(a.institution)}</option>`).join("");
}

$("#account-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    await api("POST", "/api/accounts", { institution: e.target.institution.value.trim(), type: e.target.type.value });
    e.target.reset();
    showError();
    refresh();
  } catch (err) { showError(err); }
});

// ---------- transactions ----------

async function loadTransactions() {
  const txns = await api("GET", "/api/transactions");
  const name = (id) => { const a = accounts.find((x) => x.id === id); return a ? `${a.type} · ${esc(a.institution)}` : "?"; };
  $("#txns").innerHTML = txns
    .sort((a, b) => b.date.localeCompare(a.date))
    .map((t) => `<tr>
      <td>${t.date}</td><td>${name(t.accountId)}</td><td>${t.kind}</td>
      <td class="num">${money(t.kind === "withdrawal" ? -t.amountCents : t.amountCents)}</td>
      <td><button class="link" data-del="${t.id}" title="Delete">✕</button></td></tr>`)
    .join("");
}

$("#txns").addEventListener("click", async (e) => {
  const id = e.target.dataset.del;
  if (!id) return;
  try { await api("DELETE", `/api/transactions/${id}`); refresh(); } catch (err) { showError(err); }
});

$("#txn-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  try {
    await api("POST", "/api/transactions", {
      accountId: parseInt(f.accountId.value),
      date: f.date.value,
      kind: f.kind.value,
      amountCents: toCents(f.amount.value),
    });
    f.amount.value = "";
    showError();
    refresh();
  } catch (err) { showError(err); }
});

// ---------- "can I deposit this?" ----------

$("#check-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const out = $("#check-result");
  try {
    const r = await api("POST", "/api/check", { type: e.target.type.value, amountCents: toCents(e.target.amount.value) });
    out.className = "result " + (r.ok ? "ok" : "bad");
    out.textContent = r.message;
    showError();
  } catch (err) { showError(err); }
});

// ---------- "where should my next dollar go?" ----------

$("#suggest-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  try {
    const list = await api("GET",
      `/api/suggest?incomeCents=${toCents(f.income.value)}&firstHome=${f.firstHome.checked}`);
    $("#suggestions").innerHTML = list.length
      ? list.map((s) => `<li><b>${s.account}</b> (${money(s.room)} room)<br><span>${esc(s.reason)}</span></li>`).join("")
      : "<li>No room left in any account this year.</li>";
    showError();
  } catch (err) { showError(err); }
});

// ---------- log in / sign up / log out ----------

let mode = "login";

function showAuth() {
  $("#app-view").hidden = true;
  $("#who").hidden = true;
  $("#nav").hidden = true;
  stopStream();
  $("#auth-view").hidden = false;
  showPane("login");
  setMode("login"); // always come back to the "Log in" tab
}

function showApp(user) {
  $("#auth-view").hidden = true;
  $("#app-view").hidden = false;
  $("#who").hidden = false;
  $("#nav").hidden = false;
  $("#who-email").textContent = user.email; // textContent never runs HTML
}

// Which part of the login card is visible: "login", "forgot" or "reset".
function showPane(name) {
  ["login", "forgot", "reset"].forEach((p) => ($(`#${p}-pane`).hidden = p !== name));
  document.querySelectorAll(".auth-error, .auth-ok").forEach((el) => (el.textContent = ""));
}

// ---------- show / hide password (the eye button) ----------

const EYE = '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M1 12s4-7 11-7 11 7 11 7-4 7-11 7S1 12 1 12z"/><circle cx="12" cy="12" r="3"/></svg>';
const EYE_OFF = '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M17.9 17.9A10.4 10.4 0 0 1 12 19C5 19 1 12 1 12a18.5 18.5 0 0 1 5.1-5.9M9.9 4.2A9.6 9.6 0 0 1 12 4c7 0 11 7 11 7a18.6 18.6 0 0 1-2.2 3.2M14.1 14.1a3 3 0 1 1-4.2-4.2"/><path d="M1 1l22 22"/></svg>';

document.querySelectorAll(".eye").forEach((btn) => {
  btn.innerHTML = EYE;
  btn.addEventListener("click", () => {
    const input = btn.previousElementSibling;
    const showing = input.type === "text";
    input.type = showing ? "password" : "text";
    btn.innerHTML = showing ? EYE : EYE_OFF;
    btn.setAttribute("aria-label", showing ? "Show password" : "Hide password");
    btn.setAttribute("aria-pressed", String(!showing));
  });
});

// ---------- log in / create account ----------

function setMode(m) {
  mode = m;
  document.querySelectorAll(".tab").forEach((t) => t.classList.toggle("active", t.dataset.mode === m));
  $("#auth-submit").textContent = m === "login" ? "Log in" : "Create account";
  $("#pw-hint").hidden = m === "login";
  $("#to-forgot").hidden = m !== "login";
  $("#auth-form").password.autocomplete = m === "login" ? "current-password" : "new-password";
  $("#auth-error").textContent = "";
}
document.querySelectorAll(".tab").forEach((tab) => tab.addEventListener("click", () => setMode(tab.dataset.mode)));

$("#auth-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  try {
    const user = await api("POST", `/api/${mode}`, { email: f.email.value, password: f.password.value });
    f.reset();
    $("#auth-error").textContent = "";
    await enterApp(user);
  } catch (err) {
    $("#auth-error").textContent = err.message;
  }
});

// ---------- forgot password ----------

$("#to-forgot").addEventListener("click", () => {
  showPane("forgot");
  $("#forgot-form").email.value = $("#auth-form").email.value; // carry over what they typed
});
document.querySelectorAll(".back-to-login").forEach((b) => b.addEventListener("click", () => showPane("login")));

$("#forgot-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    const r = await api("POST", "/api/password/forgot", { email: e.target.email.value });
    $("#forgot-msg").textContent = r.message;
    $("#forgot-error").textContent = "";
  } catch (err) {
    $("#forgot-error").textContent = err.message;
  }
});

// ---------- reset password (from the emailed link: /?reset=TOKEN) ----------

const resetToken = new URLSearchParams(location.search).get("reset");
if (resetToken) {
  // Remove the token from the address bar so it isn't left in browser history.
  history.replaceState(null, "", location.pathname);
}

$("#reset-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    await api("POST", "/api/password/reset", { token: resetToken, password: e.target.password.value });
    e.target.reset();
    showPane("login");
    $("#auth-msg").textContent = "Password updated. Log in with your new password.";
  } catch (err) {
    $("#reset-error").textContent = err.message;
  }
});

$("#logout").addEventListener("click", async () => {
  clearInterval(pfTimer);
  stopStream();
  await api("POST", "/api/logout");
  showAuth();
});

async function enterApp(user) {
  showApp(user);
  showView("portfolio"); // home screen: account value and holdings first
  await loadProfile();   // the room tracker loads in the background
  await refresh();
}

// ---------- navigation: Portfolio (home) / Markets / Room tracker ----------

document.querySelectorAll(".nav-btn").forEach((btn) =>
  btn.addEventListener("click", () => showView(btn.dataset.view)));

// view: "tracker", "markets" or "portfolio". open: a stock to show in Markets.
async function showView(view, open) {
  document.querySelectorAll(".nav-btn").forEach((b) => b.classList.toggle("active", b.dataset.view === view));
  $("#tracker-view").hidden = view !== "tracker";
  $("#markets-view").hidden = view !== "markets";
  $("#portfolio-view").hidden = view !== "portfolio";
  clearInterval(pfTimer);
  if (view === "markets") {
    await loadMarkets();
    if (open) openStock(open);
  } else {
    stopStream(); // no live price stream needed here: save the data budget
  }
  if (view === "portfolio") openPortfolio();
}

// ---------- markets ----------

const INDEXES = [
  { symbol: "SPY", label: "S&P 500" },
  { symbol: "QQQ", label: "NASDAQ-100" },
  { symbol: "DIA", label: "Dow Jones" },
  { symbol: "EWC", label: "Canada" },
];
let watchlist = [];
const quotes = {}; // latest quote per symbol

const pct = (p) => (p >= 0 ? "+" : "") + p.toFixed(2) + "%";
const signed = (c) => (c >= 0 ? "+" : "-") + money(Math.abs(c)).replace("-", "");
const dir = (c) => (c > 0 ? "up" : c < 0 ? "down" : "");

async function loadMarkets() {
  $("#market-error").textContent = "";
  detail = null;
  $("#stock-view").hidden = true;
  $("#market-lists").hidden = false;
  try {
    watchlist = await api("GET", "/api/watchlist");
  } catch (err) {
    $("#market-error").textContent = err.message;
    return;
  }
  renderIndexes();
  renderWatchlist();
  startStream();
}

function renderIndexes() {
  $("#indexes").innerHTML = INDEXES.map((ix) => `
    <div class="index open" data-symbol="${ix.symbol}" data-open="${ix.symbol}" data-name="${ix.label}">
      <div class="ix-label">${ix.label} <span>${ix.symbol}</span></div>
      <div class="ix-price" data-field="price">—</div>
      <div class="ix-change" data-field="change">&nbsp;</div>
    </div>`).join("");
  INDEXES.forEach((ix) => quotes[ix.symbol] && paint(quotes[ix.symbol], false));
}

function renderWatchlist() {
  $("#watch-empty").hidden = watchlist.length > 0;
  $("#watchlist").innerHTML = watchlist.map((sym) => `
    <tr data-symbol="${esc(sym)}">
      <td><b class="open" data-open="${esc(sym)}">${esc(sym)}</b></td>
      <td class="num" data-field="price">—</td>
      <td class="num" data-field="change">&nbsp;</td>
      <td class="num"><button class="link" data-unwatch="${esc(sym)}" title="Remove from watchlist">✕</button></td>
    </tr>`).join("");
  watchlist.forEach((sym) => quotes[sym] && paint(quotes[sym], false));
}

// paint updates every place a symbol is shown, and briefly flashes
// green or red when the price moves, like a trading screen.
function paint(q, flash = true) {
  const prev = quotes[q.symbol];
  quotes[q.symbol] = q;
  document.querySelectorAll(`[data-symbol="${q.symbol}"]`).forEach((el) => {
    const price = el.querySelector('[data-field="price"]');
    const ch = el.querySelector('[data-field="change"]');
    if (!price || !ch) return; // not a price display
    price.textContent = money(q.priceCents);
    ch.textContent = `${signed(q.changeCents)} (${pct(q.changePct)})`;
    ch.className = ch.className.replace(/\b(up|down)\b/g, "").trim() + " " + dir(q.changeCents);
    if (flash && prev && prev.priceCents !== q.priceCents) {
      const cls = q.priceCents > prev.priceCents ? "flash-up" : "flash-down";
      el.classList.remove("flash-up", "flash-down");
      void el.offsetWidth; // restart the CSS animation
      el.classList.add(cls);
    }
  });
  $("#feed-note").textContent = q.source === "simulated"
    ? "Simulated prices (no market-data keys set)."
    : `Live prices from ${q.source.replace("alpaca-", "").toUpperCase()}${q.delayed ? " (delayed)" : ""}.`;
}

// ---------- live stream (Server-Sent Events) ----------

let stream = null;

function startStream() {
  stopStream();
  const symbols = [...new Set([...INDEXES.map((i) => i.symbol), ...watchlist, ...(detail ? [detail] : [])])];
  // EventSource keeps one request open; the server pushes "quote" events,
  // and the browser reconnects by itself if the connection drops.
  stream = new EventSource(`/api/market/stream?symbols=${symbols.join(",")}`);
  stream.addEventListener("quote", (e) => {
    const q = JSON.parse(e.data);
    paint(q);
    if (q.symbol === detail && !reviewing) updateTicket(); // keep "estimated cost" current
  });
}

function stopStream() {
  if (stream) stream.close();
  stream = null;
}

// ---------- search (waits until you stop typing) ----------

let searchTimer;
$("#search").addEventListener("input", (e) => {
  clearTimeout(searchTimer);
  const q = e.target.value.trim();
  if (!q) { $("#search-results").hidden = true; return; }
  // "Debounce": only search 250 ms after the last keystroke, not on every key.
  searchTimer = setTimeout(() => runSearch(q), 250);
});

async function runSearch(q) {
  try {
    const results = await api("GET", `/api/market/search?q=${encodeURIComponent(q)}`);
    const list = $("#search-results");
    list.hidden = false;
    list.innerHTML = results.length
      ? results.map((a) => `
        <li>
          <span class="open" data-open="${esc(a.symbol)}" data-name="${esc(a.name)}"><b>${esc(a.symbol)}</b> ${esc(a.name)} <small>${esc(a.exchange)}</small></span>
          <button class="star" data-watch="${esc(a.symbol)}" title="Add to watchlist">${watchlist.includes(a.symbol) ? "★" : "☆"}</button>
        </li>`).join("")
      : "<li class='none'>No matches</li>";
  } catch (err) {
    $("#market-error").textContent = err.message;
  }
}

$("#search-results").addEventListener("click", async (e) => {
  const sym = e.target.dataset.watch;
  if (!sym) return;
  try {
    watchlist = await api("PUT", `/api/watchlist/${encodeURIComponent(sym)}`);
    e.target.textContent = "★";
    renderWatchlist();
    startStream(); // include the new stock in the live stream
    $("#market-error").textContent = "";
  } catch (err) {
    $("#market-error").textContent = err.message;
  }
});

$("#watchlist").addEventListener("click", async (e) => {
  const sym = e.target.dataset.unwatch;
  if (!sym) return;
  try {
    watchlist = await api("DELETE", `/api/watchlist/${encodeURIComponent(sym)}`);
    renderWatchlist();
    startStream();
  } catch (err) {
    $("#market-error").textContent = err.message;
  }
});

// ---------- one stock: live price + chart ----------

let detail = null;     // symbol on screen, or null
let range = "1D";

// Any element with data-open="SYMBOL" opens that stock's page.
$("#markets-view").addEventListener("click", (e) => {
  const el = e.target.closest("[data-open]");
  if (el && !e.target.dataset.watch && !e.target.dataset.unwatch) openStock(el.dataset.open, el.dataset.name);
});

function openStock(sym, name) {
  detail = sym;
  $("#search-results").hidden = true;
  $("#market-lists").hidden = true;
  $("#stock-view").hidden = false;
  $("#stock-symbol").textContent = sym;
  $("#stock-name").textContent = name || "";
  $("#stock-live").dataset.symbol = sym;
  $("#stock-live [data-field=price]").textContent = "—";
  $("#stock-live [data-field=change]").textContent = "";
  $("#stock-star").textContent = watchlist.includes(sym) ? "★" : "☆";
  if (quotes[sym]) paint(quotes[sym], false);
  if (!name) fillName(sym);
  $("#trade-msg").textContent = "";
  $("#trade-form").reset();
  resetTrade();
  loadPortfolioData().then(updateTicket);
  startStream();
  loadChart();
}

async function fillName(sym) {
  try {
    const hits = await api("GET", `/api/market/search?q=${encodeURIComponent(sym)}`);
    const hit = hits.find((a) => a.symbol === sym);
    if (hit && detail === sym) $("#stock-name").textContent = `${hit.name} · ${hit.exchange}`;
  } catch { /* the name is optional */ }
}

$("#stock-back").addEventListener("click", () => {
  detail = null;
  $("#stock-view").hidden = true;
  $("#market-lists").hidden = false;
  renderWatchlist();
  startStream();
});

$("#stock-star").addEventListener("click", async () => {
  const on = watchlist.includes(detail);
  try {
    watchlist = await api(on ? "DELETE" : "PUT", `/api/watchlist/${encodeURIComponent(detail)}`);
    $("#stock-star").textContent = on ? "☆" : "★";
  } catch (err) { $("#market-error").textContent = err.message; }
});

document.querySelectorAll("#stock-view .range").forEach((b) => b.addEventListener("click", () => {
  range = b.dataset.range;
  document.querySelectorAll("#stock-view .range").forEach((x) => x.classList.toggle("active", x === b));
  loadChart();
}));

async function loadChart() {
  const sym = detail;
  $("#chart").innerHTML = '<p class="hint">Loading chart…</p>';
  try {
    const res = await api("GET", `/api/market/bars/${encodeURIComponent(sym)}?range=${range}`);
    if (sym !== detail) return; // user moved on while it loaded
    drawChart(res.bars);
  } catch (err) {
    $("#chart").innerHTML = `<p class="hint">${esc(err.message)}</p>`;
  }
}

const LABEL = { "1D": "today", "1W": "past week", "1M": "past month", "1Y": "past year", ALL: "all time" };
const when = (t, rg) => new Date(t).toLocaleString("en-CA", rg === "1D" || rg === "1W"
  ? { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" }
  : { month: "short", day: "numeric", year: rg === "1M" ? undefined : "numeric" });

// niceStep picks a round gap between axis labels ($0.50, $1, $2, $5, $10 ...).
function niceStep(span, count) {
  const raw = span / count, pow = 10 ** Math.floor(Math.log10(raw));
  return [1, 2, 2.5, 5, 10].map((m) => m * pow).find((st) => st >= raw);
}

// Where to put date labels along the bottom, and how to word them.
const TICKS = {
  "1D": { key: (d) => d.getHours(), every: 3, fmt: (d) => d.toLocaleTimeString("en-CA", { hour: "numeric" }) },
  "1W": { key: (d) => d.toDateString(), every: 1, fmt: (d) => d.toLocaleDateString("en-CA", { weekday: "short", day: "numeric" }) },
  "1M": { key: (d) => d.toDateString(), every: 7, fmt: (d) => d.toLocaleDateString("en-CA", { month: "short", day: "numeric" }) },
  "1Y": { key: (d) => d.getMonth(), every: 2, fmt: (d) => d.toLocaleDateString("en-CA", { month: "short" }) },
};
TICKS.ALL = TICKS["1Y"];

// plot draws a line chart into `box` by hand, as SVG: no chart library.
// pts: [{time, value, volume?}] in cents. Layout: line on top, optional
// volume bars under it, dates along the bottom, prices down the right.
// `base` is what "up or down" is measured against (a dashed line).
function plot(box, pts, { rg, base, volume = false, height = 240 }) {
  const W = box.clientWidth || 800;
  const R = 72;                                  // right gutter for price labels
  const PT = 10, PH = height;                    // price area: top, height
  const VH = volume ? 44 : 0, VT = PT + PH + (volume ? 8 : 0);
  const H = VT + VH + 24;                        // + room for date labels
  const plotW = W - R;

  const vals = pts.map((p) => p.value);
  const last = vals[vals.length - 1];
  let lo = Math.min(...vals, base), hi = Math.max(...vals, base);
  const pad = Math.max(100, (hi - lo) * 0.08);   // at least $1 of headroom
  lo -= pad; hi += pad;

  const x = (i) => (i / Math.max(1, pts.length - 1)) * plotW;
  const y = (v) => PT + (1 - (v - lo) / (hi - lo)) * PH;
  const color = last >= base ? "var(--green)" : "var(--bad)";
  const gid = `fill-${box.id}`;                  // unique gradient id per chart

  // Horizontal grid lines + price labels at round numbers.
  const step = niceStep(hi - lo, 4);
  let grid = "";
  for (let v = Math.ceil(lo / step) * step; v <= hi; v += step) {
    grid += `<line x1="0" x2="${plotW}" y1="${y(v)}" y2="${y(v)}" class="grid"/>
      <text x="${plotW + 8}" y="${y(v) + 4}" class="axis">${(v / 100).toLocaleString("en-CA", { minimumFractionDigits: step < 100 ? 2 : 0 })}</text>`;
  }

  // Vertical lines + date labels where the hour/day/month changes.
  const t = TICKS[rg];
  let lastKey = null, count = 0;
  pts.forEach((p, i) => {
    const d = new Date(p.time), k = t.key(d);
    if (k === lastKey) return;
    lastKey = k;
    if (i === 0 || count++ % t.every) return;
    grid += `<line x1="${x(i)}" x2="${x(i)}" y1="${PT}" y2="${VT + VH}" class="grid"/>
      <text x="${x(i) + 4}" y="${H - 6}" class="axis">${t.fmt(d)}</text>`;
  });

  // Volume bars, scaled to the busiest bar.
  let vol = "";
  if (volume) {
    const vmax = Math.max(...pts.map((p) => p.volume), 1);
    const bw = Math.max(1, plotW / pts.length - 1);
    vol = pts.map((p, i) => {
      const h = (p.volume / vmax) * VH;
      return `<rect x="${(x(i) - bw / 2).toFixed(1)}" y="${(VT + VH - h).toFixed(1)}" width="${bw.toFixed(1)}" height="${h.toFixed(1)}"/>`;
    }).join("");
  }

  const line = vals.map((v, i) => `${i ? "L" : "M"}${x(i).toFixed(1)},${y(v).toFixed(1)}`).join("");
  const area = `${line}L${x(pts.length - 1)},${PT + PH}L0,${PT + PH}Z`;

  box.innerHTML = `
    <svg viewBox="0 0 ${W} ${H}" width="100%" height="${H}" role="img">
      <defs><linearGradient id="${gid}" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0" stop-color="${color}" stop-opacity=".28"/><stop offset="1" stop-color="${color}" stop-opacity="0"/>
      </linearGradient></defs>
      ${grid}
      <line x1="0" x2="${plotW}" y1="${y(base)}" y2="${y(base)}" class="base"/>
      <path d="${area}" fill="url(#${gid})"/>
      <path d="${line}" fill="none" stroke="${color}" stroke-width="1.8" stroke-linejoin="round"/>
      <g class="vol">${vol}</g>
      <line class="cross" x1="0" x2="0" y1="${PT}" y2="${VT + VH}" visibility="hidden"/>
      <circle class="dot" r="4" fill="${color}" stroke="#fff" stroke-width="2" visibility="hidden"/>
    </svg>
    <div class="tip" hidden></div>`;

  // Hover: show the value at the point under the mouse (or finger).
  const svg = box.querySelector("svg"), tip = box.querySelector(".tip");
  const cross = box.querySelector(".cross"), dot = box.querySelector(".dot");
  const show = (on) => { tip.hidden = !on; cross.setAttribute("visibility", on ? "visible" : "hidden"); dot.setAttribute("visibility", on ? "visible" : "hidden"); };
  const move = (e) => {
    const r = svg.getBoundingClientRect();
    const px = ((e.touches ? e.touches[0].clientX : e.clientX) - r.left) * (W / r.width);
    const i = Math.max(0, Math.min(pts.length - 1, Math.round((px / plotW) * (pts.length - 1))));
    cross.setAttribute("x1", x(i)); cross.setAttribute("x2", x(i));
    dot.setAttribute("cx", x(i)); dot.setAttribute("cy", y(vals[i]));
    tip.textContent = `${money(vals[i])} · ${when(pts[i].time, rg)}`;
    tip.style.left = `${Math.min(r.width - 190, Math.max(0, (x(i) / W) * r.width - 95))}px`;
    show(true);
  };
  svg.addEventListener("mousemove", move);
  svg.addEventListener("touchmove", move, { passive: true });
  svg.addEventListener("mouseleave", () => show(false));
}

// drawChart: one stock's price chart, period change and stats.
function drawChart(bars) {
  if (!bars.length) {
    $("#chart").innerHTML = '<p class="hint">No trades in this period yet (markets may be closed).</p>';
    $("#period").textContent = "";
    $("#stats").innerHTML = "";
    return;
  }
  const first = bars[0].open, last = bars[bars.length - 1].close;
  const q = quotes[detail];
  const base = range === "1D" && q ? q.prevCloseCents : first;
  plot($("#chart"), bars.map((b) => ({ time: b.time, value: b.close, volume: b.volume })), { rg: range, base, volume: true });

  const change = last - base;
  $("#period").innerHTML = `<span class="${dir(change)}">${signed(change)} (${pct((change / base) * 100)})</span> ${LABEL[range]}` +
    (range === "1D" ? ` <span class="legend">┄ previous close ${money(base)}</span>` : "");
  $("#stats").innerHTML = [
    ["Open", money(first)], ["High", money(Math.max(...bars.map((b) => b.high)))],
    ["Low", money(Math.min(...bars.map((b) => b.low)))],
    ["Volume", bars.reduce((s, b) => s + b.volume, 0).toLocaleString("en-CA")],
  ].map(([k, v]) => `<div><dt>${k}</dt><dd>${v}</dd></div>`).join("");
}

// ---------- buy / sell (paper trading) ----------

let side = "buy";
let pf = null;          // latest /api/portfolio, for buying power and shares owned
let reviewing = false;  // first click = review, second click = place the order
let orderKey = null;    // Idempotency-Key for the order being reviewed

async function loadPortfolioData() {
  try { pf = await api("GET", "/api/portfolio"); } catch { pf = null; }
  return pf;
}

function resetTrade() {
  reviewing = false;
  orderKey = null; // anything changed: it's a different order now
  $("#trade-review").hidden = true;
  $("#trade-error").textContent = "";
  updateTicket();
}

document.querySelectorAll(".side").forEach((b) => b.addEventListener("click", () => {
  side = b.dataset.side;
  document.querySelectorAll(".side").forEach((x) => x.classList.toggle("active", x === b));
  $("#trade-msg").textContent = "";
  resetTrade();
}));

$("#trade-form").addEventListener("input", () => { $("#trade-msg").textContent = ""; resetTrade(); });

// updateTicket shows the estimate, buying power and shares owned as you type.
function updateTicket() {
  const f = $("#trade-form");
  const limit = f.type.value === "limit";
  $("#limit-row").hidden = !limit;
  f.limit.required = limit;
  const qty = Number(f.quantity.value) || 0;
  const price = limit ? Math.round(Number(f.limit.value) * 100) : quotes[detail]?.priceCents;
  const owned = pf?.positions.find((p) => p.symbol === detail)?.quantity || 0;
  const lines = [];
  if (qty && price) lines.push(`${side === "buy" ? "Estimated cost" : "Estimated proceeds"}: <b>${money(qty * price)}</b>`);
  if (pf) lines.push(side === "buy" ? `Buying power: ${money(pf.cashCents)}` : `You own ${owned} share${owned === 1 ? "" : "s"}`);
  $("#trade-est").innerHTML = lines.join(" · ");
  const btn = $("#trade-submit");
  btn.textContent = `${reviewing ? "Confirm" : "Review"} ${side} ${detail || ""}`;
  btn.className = side === "buy" ? "buy-btn" : "sell-btn";
}

$("#trade-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  const qty = Number(f.quantity.value);
  const limit = f.type.value === "limit";
  const limitCents = limit ? Math.round(Number(f.limit.value) * 100) : 0;
  $("#trade-error").textContent = "";

  // Step 1: review. Real apps make you confirm before money moves.
  if (!reviewing) {
    reviewing = true;
    // One random key per order. If this exact order is sent twice (a retry
    // after a dropped connection), the server places it only once.
    orderKey = crypto.randomUUID();
    const what = `${side === "buy" ? "Buy" : "Sell"} ${qty} ${detail}`;
    $("#trade-review").innerHTML = limit
      ? `${what} <b>only if</b> the price ${side === "buy" ? "drops to" : "rises to"} ${money(limitCents)} ${side === "buy" ? "or less" : "or more"}. It waits until then.`
      : `${what} <b>now</b> at the market price (about ${money(qty * (quotes[detail]?.priceCents || 0))}).`;
    $("#trade-review").hidden = false;
    updateTicket();
    return;
  }

  // Step 2: place it.
  const body = { symbol: detail, side, type: f.type.value, quantity: qty };
  if (limit) body.limitPriceCents = limitCents;
  try {
    const o = await placeWithRetry(body, orderKey);
    $("#trade-msg").textContent = o.status === "filled"
      ? `✓ ${o.side === "buy" ? "Bought" : "Sold"} ${o.quantity} ${o.symbol} at ${money(o.fillPriceCents)}.`
      : `✓ Limit order placed: ${o.side} ${o.quantity} ${o.symbol} at ${money(o.limitPriceCents)}. See Portfolio to cancel it.`;
    f.quantity.value = "";
    await loadPortfolioData();
  } catch (err) {
    $("#trade-error").textContent = err.message;
  }
  // Back to "review" mode, but keep the message or error on screen.
  reviewing = false;
  $("#trade-review").hidden = true;
  updateTicket();
});

// placeWithRetry sends the order, and if the network fails (no answer at
// all), tries again up to 2 more times with the SAME key. Safe because the
// server replays the first answer instead of buying twice.
async function placeWithRetry(body, key) {
  for (let attempt = 1; ; attempt++) {
    try {
      return await api("POST", "/api/orders", body, { "Idempotency-Key": key });
    } catch (err) {
      // fetch() throws TypeError when there's no response at all; a normal
      // error answer (e.g. "not enough cash") is final, so don't retry it.
      if (!(err instanceof TypeError) || attempt === 3) throw err;
      await new Promise((r) => setTimeout(r, 500 * attempt));
    }
  }
}

// ---------- portfolio page ----------

let pfRange = "1M";
let pfTimer = null;

document.querySelectorAll("#portfolio-view .range").forEach((b) => b.addEventListener("click", () => {
  pfRange = b.dataset.range;
  document.querySelectorAll("#portfolio-view .range").forEach((x) => x.classList.toggle("active", x === b));
  loadHistory();
}));

// Clicking a stock in your holdings opens its page in Markets.
$("#holdings").addEventListener("click", (e) => {
  const el = e.target.closest("[data-open]");
  if (el) showView("markets", el.dataset.open);
});

async function loadPortfolio() {
  const p = await loadPortfolioData();
  if (!p) { $("#pf-error").textContent = "Couldn't load your portfolio."; return; }
  $("#pf-error").textContent = "";
  $("#pf-total").textContent = money(p.totalCents);
  $("#pf-gain").innerHTML = `<span class="${dir(p.gainCents)}">${signed(p.gainCents)} (${pct(p.gainPct)})</span> all time · ` +
    `<span class="${dir(p.dayChangeCents)}">${signed(p.dayChangeCents)}</span> today<br>` +
    `<small>Realized (sold): <span class="${dir(p.realizedCents)}">${signed(p.realizedCents)}</span> · ` +
    `Unrealized (still own): <span class="${dir(p.unrealizedCents)}">${signed(p.unrealizedCents)}</span></small>`;
  $("#pf-cards").innerHTML = [
    ["Buying power", p.cashCents, "Cash you can spend now"],
    ["Invested", p.investedCents, "Live value of your shares"],
    ["Reserved", p.reservedCents, "Set aside for waiting buy orders"],
  ].map(([k, v, hint]) => `<div title="${hint}"><dt>${k}</dt><dd>${money(v)}</dd></div>`).join("");

  $("#pf-empty").hidden = p.positions.length > 0;
  $("#holdings-table").hidden = p.positions.length === 0;
  $("#holdings").innerHTML = p.positions.map((h) => `
    <tr>
      <td><b class="open" data-open="${esc(h.symbol)}">${esc(h.symbol)}</b></td>
      <td class="num">${h.quantity}</td>
      <td class="num">${money(h.avgCostCents)}</td>
      <td class="num">${money(h.priceCents)}${h.priceIsLive ? "" : ' <span title="Live price unavailable">*</span>'}</td>
      <td class="num">${money(h.valueCents)}</td>
      <td class="num ${dir(h.gainCents)}">${signed(h.gainCents)}<br><small>${pct(h.gainPct)}</small></td>
      <td class="num ${dir(h.dayChangeCents)}">${signed(h.dayChangeCents)}</td>
      <td class="num">${h.weightPct.toFixed(1)}%</td>
    </tr>`).join("");
}

async function loadHistory() {
  const box = $("#pf-chart");
  try {
    const h = await api("GET", `/api/portfolio/history?range=${pfRange}`);
    if (h.points.length < 2) {
      box.innerHTML = '<p class="hint">Your chart fills in as time passes: a point is saved every 15 minutes.</p>';
      $("#pf-period").textContent = "";
      return;
    }
    const pts = h.points.map((p) => ({ time: p.time, value: p.valueCents }));
    plot(box, pts, { rg: pfRange, base: pts[0].value, height: 150 }); // short: holdings fit on the first screen
    $("#pf-period").innerHTML = `<span class="${dir(h.changeCents)}">${signed(h.changeCents)} (${pct(h.changePct)})</span> ${LABEL[pfRange]}`;
  } catch (err) {
    box.innerHTML = `<p class="hint">${esc(err.message)}</p>`;
  }
}

// ---------- activity: every order, with Cancel for waiting ones ----------

let orders = [];
let filter = "all";

document.querySelectorAll("[data-filter]").forEach((b) => b.addEventListener("click", () => {
  filter = b.dataset.filter;
  document.querySelectorAll("[data-filter]").forEach((x) => x.classList.toggle("active", x === b));
  renderActivity();
}));

const STATUS = { open: "Waiting", filled: "Filled", cancelled: "Cancelled", rejected: "Rejected" };
const stamp = (t) => new Date(t).toLocaleString("en-CA", { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });

async function loadActivity() {
  try {
    orders = await api("GET", "/api/orders");
    renderActivity();
  } catch (err) {
    $("#pf-error").textContent = err.message;
  }
}

function renderActivity() {
  const shown = orders.filter((o) => filter === "all" || o.status === filter);
  $("#activity-table").hidden = shown.length === 0;
  $("#activity-empty").hidden = shown.length > 0;
  $("#activity-empty").textContent = orders.length ? "No orders match this filter." : "No orders yet.";
  $("#activity").innerHTML = shown.map((o) => {
    const price = o.fillPriceCents ?? o.limitPriceCents;
    return `
    <tr>
      <td>${stamp(o.filledAt || o.createdAt)}</td>
      <td><b class="${o.side === "buy" ? "up" : "down"}">${o.side === "buy" ? "Buy" : "Sell"}</b> ${o.quantity}
        <b class="open" data-open="${esc(o.symbol)}">${esc(o.symbol)}</b></td>
      <td>${o.type === "limit" ? `Limit ${money(o.limitPriceCents)}` : "Market"}</td>
      <td><span class="badge ${o.status}">${STATUS[o.status]}</span></td>
      <td class="num">${o.status === "filled" ? money(price) : "—"}</td>
      <td class="num">${o.status === "filled" ? money(price * o.quantity) : o.status === "open" ? `<small>${o.side === "buy" ? "up to" : "at least"} ${money(price * o.quantity)}</small>` : "—"}</td>
      <td class="num">${o.status === "open" ? `<button class="link" data-cancel="${o.id}">Cancel</button>` : ""}</td>
    </tr>`;
  }).join("");
}

// Cancel a waiting order; any cash set aside for it comes back.
$("#activity").addEventListener("click", async (e) => {
  const id = e.target.dataset.cancel;
  if (id) {
    e.target.disabled = true;
    try {
      orders = await api("DELETE", `/api/orders/${id}`);
      renderActivity();
      loadPortfolio(); // buying power changed
      loadLedger();
    } catch (err) {
      $("#pf-error").textContent = err.message;
      e.target.disabled = false;
    }
    return;
  }
  const el = e.target.closest("[data-open]");
  if (el) showView("markets", el.dataset.open);
});

// ---------- statement: the double-entry ledger ----------

// Friendly names for ledger accounts.
const ACCOUNT = (a) => ({
  cash: "Cash", reserved: "Set aside for orders", opening: "Starting money", realized_pnl: "Profit / loss (sold)",
})[a] || (a.startsWith("securities:") ? `${a.slice(11)} shares (at cost)` : a);

// What you have first (cash, set aside, shares), then where it came from.
const rank = (a) => a === "cash" ? 0 : a === "reserved" ? 1 : a.startsWith("securities:") ? 2 : a === "opening" ? 3 : 4;

async function loadLedger() {
  try {
    const l = await api("GET", "/api/ledger");
    const badge = $("#recon");
    badge.className = `badge ${l.reconciled ? "filled" : "rejected"}`;
    badge.textContent = l.reconciled ? "✓ Books balance" : "⚠ Books don't balance";
    badge.title = l.reconciled ? "The ledger matches your cash, money set aside and shares, to the cent." : l.problems.join("; ");

    $("#books").innerHTML = Object.entries(l.balances)
      .sort(([a], [b]) => rank(a) - rank(b) || a.localeCompare(b))
      .map(([acct, c]) => `<div><dt>${esc(ACCOUNT(acct))}</dt><dd>${money(c)}</dd></div>`).join("");

    $("#ledger").innerHTML = l.entries.length ? `
      <table class="quotes">
        <thead><tr><th>When</th><th>What happened</th><th>Account</th><th class="num">Debit (+)</th><th class="num">Credit (−)</th></tr></thead>
        <tbody>${l.entries.map((e) => e.lines.map((ln, i) => `
          <tr class="${i === 0 ? "entry-first" : ""}">
            <td>${i === 0 ? stamp(e.at) : ""}</td>
            <td>${i === 0 ? esc(e.memo) : ""}</td>
            <td>${esc(ACCOUNT(ln.account))}</td>
            <td class="num">${ln.amountCents > 0 ? money(ln.amountCents) : ""}</td>
            <td class="num">${ln.amountCents < 0 ? money(-ln.amountCents) : ""}</td>
          </tr>`).join("")).join("")}
        </tbody>
      </table>` : '<p class="hint">Nothing yet: your first trade adds the $100,000 starting entry.</p>';
  } catch (err) {
    $("#pf-error").textContent = err.message;
  }
}

function openPortfolio() {
  loadPortfolio();
  loadHistory();
  loadActivity();
  loadLedger();
  // Refresh every 15 seconds while you're looking: prices keep moving.
  clearInterval(pfTimer);
  pfTimer = setInterval(() => { loadPortfolio(); loadActivity(); loadLedger(); }, 15000); // waiting orders may fill
}

// ---------- start ----------

async function refresh() {
  await loadAccounts();
  await Promise.all([loadSummary(), loadTransactions()]);
}

// Today's date in the user's own time zone (toISOString() would use UTC and
// show tomorrow's date in Toronto every evening after 7 pm).
const today = new Date(Date.now() - new Date().getTimezoneOffset() * 60000);
$("#txn-form").date.value = today.toISOString().slice(0, 10);
// On page load: opened from a reset email? Show the reset form.
// Otherwise, already logged in (valid cookie)? Go straight to the app.
if (resetToken) {
  showAuth();
  showPane("reset");
} else {
  api("GET", "/api/me").then(enterApp).catch(() => showAuth());
}
