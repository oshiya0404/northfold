// Talks to the Go API with fetch() and redraws the page. No framework needed.

const $ = (sel) => document.querySelector(sel);
const money = (cents) =>
  (cents < 0 ? "-" : "") + "$" + (Math.abs(cents) / 100).toLocaleString("en-CA", { minimumFractionDigits: 2 });
// Escape text before putting it into HTML, so a bank name like "<script>" can't run code.
const esc = (s) => String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
const toCents = (dollars) => Math.round(parseFloat(dollars || "0") * 100);

async function api(method, path, body) {
  const res = await fetch(path, {
    method,
    headers: { "Content-Type": "application/json" },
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
  await api("POST", "/api/logout");
  showAuth();
});

async function enterApp(user) {
  showApp(user);
  await loadProfile();
  await refresh();
}

// ---------- navigation: Room tracker / Markets ----------

document.querySelectorAll(".nav-btn").forEach((btn) =>
  btn.addEventListener("click", () => showView(btn.dataset.view)));

function showView(view) {
  document.querySelectorAll(".nav-btn").forEach((b) => b.classList.toggle("active", b.dataset.view === view));
  $("#tracker-view").hidden = view !== "tracker";
  $("#markets-view").hidden = view !== "markets";
  if (view === "markets") loadMarkets();
  else stopStream(); // no live prices needed on the tracker: save the data budget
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
    <div class="index" data-symbol="${ix.symbol}">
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
      <td><b>${esc(sym)}</b></td>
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
    el.querySelector('[data-field="price"]').textContent = money(q.priceCents);
    const ch = el.querySelector('[data-field="change"]');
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
  const symbols = [...new Set([...INDEXES.map((i) => i.symbol), ...watchlist])];
  // EventSource keeps one request open; the server pushes "quote" events,
  // and the browser reconnects by itself if the connection drops.
  stream = new EventSource(`/api/market/stream?symbols=${symbols.join(",")}`);
  stream.addEventListener("quote", (e) => paint(JSON.parse(e.data)));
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
          <span><b>${esc(a.symbol)}</b> ${esc(a.name)} <small>${esc(a.exchange)}</small></span>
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
