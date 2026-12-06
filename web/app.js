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
  if (res.status === 401 && !path.startsWith("/api/login") && !path.startsWith("/api/signup")) {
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
  $("#auth-view").hidden = false;
}

function showApp(user) {
  $("#auth-view").hidden = true;
  $("#app-view").hidden = false;
  $("#who").hidden = false;
  $("#who-email").textContent = user.email; // textContent never runs HTML
}

document.querySelectorAll(".tab").forEach((tab) =>
  tab.addEventListener("click", () => {
    mode = tab.dataset.mode;
    document.querySelectorAll(".tab").forEach((t) => t.classList.toggle("active", t === tab));
    $("#auth-submit").textContent = mode === "login" ? "Log in" : "Create account";
    $("#pw-hint").hidden = mode === "login";
    $("#auth-form").password.autocomplete = mode === "login" ? "current-password" : "new-password";
    $("#auth-error").textContent = "";
  }));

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

$("#logout").addEventListener("click", async () => {
  await api("POST", "/api/logout");
  showAuth();
});

async function enterApp(user) {
  showApp(user);
  await loadProfile();
  await refresh();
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
// On page load: already logged in (valid cookie)? Go straight to the app.
api("GET", "/api/me").then(enterApp).catch(() => showAuth());
