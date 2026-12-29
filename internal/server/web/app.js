"use strict";

// ---------- helpers ----------
const $ = (id) => document.getElementById(id);
function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "checked" || k === "disabled" || k === "selected") el[k] = !!v;
    else el.setAttribute(k, v);
  }
  for (const kid of kids.flat()) {
    if (kid === null || kid === undefined || kid === false) continue;
    el.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
  return el;
}
const clear = (el) => { while (el.firstChild) el.removeChild(el.firstChild); return el; };

const ICON = {
  power: '<path d="M12 3v9"/><path d="M6.4 6.6a8 8 0 1 0 11.2 0"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  scan: '<circle cx="11" cy="11" r="6"/><path d="m20 20-4.2-4.2"/>',
  refresh: '<path d="M20 12a8 8 0 1 1-2.3-5.7"/><path d="M20 4v5h-5"/>',
  trash: '<path d="M4 7h16"/><path d="M9 7V4h6v3"/><path d="M6 7l1 13h10l1-13"/>',
  eyeoff: '<path d="M3 3l18 18"/><path d="M10.6 6.1A9.8 9.8 0 0 1 12 6c5 0 8.5 4.5 9 6a10 10 0 0 1-2.6 3.7"/><path d="M6.3 7.4A10 10 0 0 0 3 12c.5 1.500 4 6 9 6a9 9 0 0 0 3.300-.6"/>',
  stop: '<rect x="6" y="6" width="12" height="12" rx="2"/>',
  more: '<circle cx="5" cy="12" r="1.200"/><circle cx="12" cy="12" r="1.200"/><circle cx="19" cy="12" r="1.200"/>',
  tunnel: '<path d="M3 18a9 9 0 0 1 18 0"/><path d="M7 18a5 5 0 0 1 10 0"/><path d="M12 18v-3"/>',
  desync: '<path d="M4 8h10"/><path d="M4 16h16"/><path d="m16 5 4 3-4 3"/>',
  off: '<circle cx="12" cy="12" r="8"/><path d="m6.300 6.300 11.400 11.400"/>',
  x: '<path d="M6 6l12 12M18 6 6 18"/>',
  check: '<path d="m5 12.500 4.500 4.500L19 7.500"/>',
  checkall: '<path d="m3 12.500 4 4L14 8"/><path d="m11 16.500.5.5L21 8"/>',
  copy: '<rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V6a2 2 0 0 1 2-2h8"/>',
  download: '<path d="M12 4v11"/><path d="m7.500 11 4.500 4.500 4.500-4.500"/><path d="M5 20h14"/>',
  folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
  eye: '<path d="M2.500 12S6 6 12 6s9.500 6 9.500 6-3.500 6-9.500 6S2.500 12 2.500 12z"/><circle cx="12" cy="12" r="2.500"/>',
  bolt: '<path d="M13 3 5 13.500h6L10 21l8-10.500h-6z"/>',
  gauge: '<path d="M4 17a8 8 0 1 1 16 0"/><path d="m12 17 4-5"/>',
  wand: '<path d="m4 20 11-11"/><path d="m14 4 1 2 2 1-2 1-1 2-1-2-2-1 2-1z"/><path d="m19 12 .6 1.400L21 14l-1.400.6L19 16l-.6-1.400L17 14l1.400-.6z"/>',
};
const svg = (name) => '<svg class="svg" viewBox="0 0 24 24" aria-hidden="true">' + (ICON[name] || "") + "</svg>";
const hydrateIcons = (root) => (root || document).querySelectorAll("[data-icon]").forEach((el) => { el.innerHTML = svg(el.dataset.icon); });
// ib builds a small icon button.
function ib(name, title, onclick, cls) {
  const b = h("button", { class: "btn sm ib " + (cls || ""), title, "aria-label": title, "data-icon": name, onclick });
  b.innerHTML = svg(name);
  return b;
}
// ask shows a modal and resolves with the id of the button pressed ("cancel" on Esc).
function ask(title, text, buttons) {
  return new Promise((resolve) => {
    const d = $("dlg");
    $("dlgTitle").textContent = title;
    $("dlgText").textContent = text;
    const row = clear($("dlgBtns"));
    for (const [id, label, cls] of buttons) row.append(h("button", { class: "btn " + (cls || ""), onclick: () => d.close(id) }, label));
    d.returnValue = "";
    d.onclose = () => resolve(d.returnValue || "cancel");
    d.showModal();
  });
}

async function api(path, body) {
  const opt = body === undefined ? {} : {
    method: "POST", headers: { "Content-Type": "application/json", "X-LDPI": "1" }, body: JSON.stringify(body),
  };
  const r = await fetch(path, opt);
  let data = null;
  try { data = await r.json(); } catch (_) { /* empty */ }
  if (!r.ok) throw new Error((data && data.error) || ("HTTP " + r.status));
  return data;
}

let toastTimer;
function toast(msg, err) {
  const t = $("toast");
  t.textContent = msg;
  t.className = "show" + (err ? " err" : "");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (t.className = ""), err ? 6000 : 3000);
}

async function busy(btn, label, fn) {
  if (btn.classList.contains("ib")) {
    btn.disabled = true; btn.classList.add("loading");
    try { return await fn(); } catch (e) { toast(e.message, true); } finally { btn.disabled = false; btn.classList.remove("loading"); refresh(); }
  }
  const old = btn.textContent;
  btn.disabled = true;
  btn.textContent = label;
  try { return await fn(); } catch (e) { toast(e.message, true); } finally { btn.disabled = false; btn.textContent = old; refresh(); }
}

function msClass(ms) { return !ms ? "none" : ms < 300 ? "good" : ms < 800 ? "mid" : "badv"; }
function msText(ms) { return ms ? ms + " ms" : "—"; }

// ---------- navigation ----------
let page = "home";
const SETTINGS_TABS = [["settings", "General"], ["exits", "Exits"], ["mine", "My servers"], ["sources", "Public nodes"], ["logs", "Logs"]];
SETTINGS_TABS.forEach(([id]) => {
  const sec = $("page-" + id);
  sec.prepend(h("div", { class: "subtabs" }, SETTINGS_TABS.map(([pid, label]) => h("button", { class: pid === id ? "on" : "", onclick: () => show(pid) }, label))));
});
document.querySelectorAll(".nav").forEach((b) => b.addEventListener("click", () => show(b.dataset.page)));
function show(p) {
  page = p;
  const navKey = SETTINGS_TABS.some(([id]) => id === p) ? "settings" : p;
  document.querySelectorAll(".nav").forEach((b) => b.classList.toggle("active", b.dataset.page === navKey));
  document.querySelectorAll(".page").forEach((s) => s.classList.toggle("active", s.id === "page-" + p));
  if (p === "exits") loadExits();
  if (p === "mine") loadNodes();
  if (p === "logs") loadLogs();
  if (p === "settings") loadExt();
  if (p === "catalog") loadCatalog().catch((e) => toast(e.message, true));
}

// ---------- state ----------
let S = null;
async function refresh() {
  try { S = await api("/api/state"); } catch (e) { return; }
  render();
}

const PHASE = {
  running: "Protected", degraded: "Degraded", starting: "Starting…", installing: "Installing…",
  stopped: "Off", error: "Needs attention",
};

function render() {
  const st = S.status, set = S.settings;
  $("ver").textContent = "v" + S.version.replace(/^v/, "");
  renderHome();
  renderBanners();
  renderSites();
  renderSources();
  renderSettings();
}

function banner(kind, text, ...actions) {
  return h("div", { class: "banner " + kind }, h("div", { class: "grow" }, text), ...actions);
}

function renderBanners() {
  const b = clear($("banners")), st = S.status;
  if (st.legacy) {
    b.append(banner("warn", "The old script install (C:\\mihomo) may block port " + S.settings.mixedPort + ".",
      h("button", { class: "btn", onclick: (e) => busy(e.currentTarget, "Removing…", () => api("/api/legacy/cleanup", {}).then(() => toast("Old install removed"))) }, "Remove it")));
  }
  if (st.pending) {
    b.append(banner("bad",
      h("span", {}, h("b", {}, st.pending.name), " has no published checksum. SHA-256: ",
        h("code", {}, st.pending.sha256), ". Install only if it matches a hash you can verify (e.g. on VirusTotal)."),
      h("button", { class: "btn", onclick: (e) => busy(e.currentTarget, "Installing…", () => api("/api/trust", st.pending)) }, "Trust & install")));
  }
  if (st.phase === "error" && !st.pending && S.settings.mode !== "off") {
    b.append(banner("bad", st.message, h("button", { class: "btn", onclick: (e) => busy(e.currentTarget, "Retrying…", () => api("/api/retry", {})) }, "Retry")));
  }
  if ((st.warnings || []).length) b.append(banner("warn", st.warnings[st.warnings.length - 1]));
  if (!st.admin && S.platform.full) {
    b.append(banner("info", "No administrator rights: whole-device mode and desync are off."));
  }
  if (S.update && S.update.available) {
    b.append(banner("info", "LiberationDPI " + S.update.latest + " is available.",
      h("button", { class: "btn primary", onclick: (e) => busy(e.currentTarget, "Updating…", () => api("/api/update/apply", {}).then(() => toast("Restarting into the new version…"))) }, "Install update")));
  }
}

function renderHome() {
  const st = S.status, set = S.settings;
  const off = set.mode === "off";
  const phase = off ? "stopped" : st.phase;
  $("power").className = "power " + phase;
  $("power").innerHTML = svg("power");
  $("power").onclick = () => setMode(off ? (localStorage.ldpiMode || "smart") : "off");
  if (!off) localStorage.ldpiMode = set.mode;
  $("phaseTitle").textContent = off ? "Off" : phase === "running" ? "On" : (PHASE[phase] || phase);
  $("phaseMsg").textContent = off ? "Nothing is changed on this computer." : phase === "running" ? "" : st.message;
  $("modeSeg").hidden = off;
  document.querySelectorAll("#modeSeg button").forEach((b) => b.classList.toggle("on", b.dataset.mode === set.mode));
  const route = st.route || [];
  const kind = off ? "" : st.onCommunity ? "Public node" : st.exit && /warp/i.test(st.exit + route.join(" ")) ? "Cloudflare WARP" : st.exit ? "Node" : "";
  $("nodeName").textContent = off || !st.exit ? "—" : st.exit;
  $("nodeSub").textContent = off ? "" : !st.exit
    ? (st.desyncRunning ? "No exit in use. Blocked sites use desync." : "No exit connected yet.")
    : [kind, st.exitDelay ? st.exitDelay + " ms" : "", st.tunActive ? "whole device" : "browser proxy"].filter(Boolean).join(" · ") + (st.onCommunity ? " · avoid banking and email" : "");
  const n = (S.sites || []).filter((x) => x.status !== "open").length;
  $("homeSites").textContent = off ? "" : n + " site" + (n === 1 ? "" : "s") + " unblocked";
}

// ---------- mode ----------
async function setMode(mode) {
  try { await api("/api/settings", { mode }); } catch (e) { toast(e.message, true); }
  setTimeout(refresh, 300);
}
document.querySelectorAll("#modeSeg button").forEach((b) => b.addEventListener("click", () => setMode(b.dataset.mode)));

// ---------- diagnose ----------
function verdictTag(v) {
  return { open: ["Not blocked", "ok"], desync: ["Desync", "ok"], tunnel: ["Tunnel", "warn"], unreachable: ["Unreachable", "bad"] }[v] || [v, ""];
}
function stepTag(name, r) {
  if (!r) return h("span", { class: "tag" }, name + ": not tried");
  return h("span", { class: "tag " + (r.ok ? "ok" : "bad"), title: r.error || "" }, name + ": " + (r.ok ? "OK " + r.ms + " ms" : r.error || "failed"));
}
function relatedBlock(list, title) {
  if (!list || !list.length) return null;
  const shown = list.filter((x) => x.verdict !== "open");
  const open = list.length - shown.length;
  const added = list.filter((x) => x.added).length;
  return h("div", { class: "related" },
    h("div", { class: "small" }, h("b", {}, title), " ", added + " unblocked" + (open ? " · " + open + " open" : "")),
    h("div", { class: "steps" }, shown.map((x) => h("span", {
      class: "tag " + (x.added ? "ok" : x.verdict === "unreachable" ? "bad" : "warn"),
      title: x.verdict === "unreachable" ? "Not reachable, skipped" : x.host,
    }, x.domain + " · " + (x.verdict === "unreachable" ? "skipped" : x.verdict)))));
}
function renderDiag(out, d) {
  const [label, cls] = verdictTag(d.verdict);
  clear(out).append(h("div", { class: "result" },
    h("div", {}, h("b", {}, d.domain), h("span", { class: "tag " + cls }, label), d.added ? h("span", { class: "tag ok" }, "added") : null),
    h("div", { class: "muted small" }, d.summary),
    h("div", { class: "steps" }, stepTag("Direct", d.direct), stepTag("Desync" + (d.strategy ? " (" + d.strategy + ")" : ""), d.desync), stepTag("Tunnel", d.tunnel)),
    relatedBlock(d.related, "Related:")));
}
async function diagnose(input, btn, out) {
  const domain = input.value.trim();
  if (!domain) return toast("Type a domain first", true);
  clear(out).append(h("div", { class: "result muted" }, "Testing " + domain + "… (up to a minute)"));
  await busy(btn, "Testing…", async () => {
    const d = await api("/api/diagnose", { domain, add: true });
    renderDiag(out, d);
    input.value = "";
  });
}
async function findRelated(domain, btn) {
  const out = clear($("diagOut"));
  out.append(h("div", { class: "result muted" }, "Scanning " + domain + "… (up to a minute)"));
  await busy(btn, "Scanning…", async () => {
    try {
      const r = await api("/api/related", { domain });
      clear(out).append(h("div", { class: "result" }, relatedBlock(r.results, "Related:") || h("div", { class: "muted small" }, "Nothing new found.")));
    } catch (e) { clear(out); throw e; }
  });
}
$("btnDiag").addEventListener("click", (e) => diagnose($("siteDomain"), e.currentTarget, $("diagOut")));
$("siteDomain").addEventListener("keydown", (e) => { if (e.key === "Enter") $("btnDiag").click(); });
$("btnSpeed").addEventListener("click", (e) => busy(e.currentTarget, "Testing…", async () => {
  $("speedOut").textContent = "";
  const r = await api("/api/speed", {});
  $("speedOut").textContent = r.mbps.toFixed(1) + " Mbps through the exit";
}));

// ---------- sites ----------
const tree = { sel: new Set(), closed: new Set(), poll: null };
const STATUS_TAG = { open: ["open", "mute"], desync: ["desync", "ok"], tunnel: ["tunnel", "ok"], unreachable: ["unreachable", "bad"] };

// Every row has the same three controls: Off / DPI / WARP, then a fixed slot
// for re-scan (main sites only) and remove, so the columns line up.
function siteActions(s, extra) {
  const desyncOK = S.status.desyncAvailable && S.settings.desync;
  const cur = s.status === "open" || s.method === "off" ? "off" : s.method;
  const setM = (m) => m !== cur && api("/api/sites", { action: "method", domain: s.domain, method: m }).then(() => { toast("Updated"); refresh(); }).catch((er) => toast(er.message, true));
  const mb = (m, icon, title, dis) => {
    const b = h("button", { class: cur === m ? "on" : "", title, "aria-label": title, disabled: dis, onclick: () => setM(m) });
    b.innerHTML = svg(icon);
    return b;
  };
  const seg = h("span", { class: "mseg" },
    mb("off", "off", "Off: leave this site alone"),
    mb("desync", "desync", desyncOK ? "DPI: bypass without a server" : "DPI is off or unavailable", !desyncOK),
    mb("tunnel", "tunnel", "WARP: send through the tunnel"));
  return h("div", { class: "acts" }, seg, extra || h("span", { class: "slot" }),
    ib("trash", "Remove", () => removeSites([s.domain]), "x"));
}

// removeSites removes sites, asking first when a main site has related sites
// that would otherwise be left behind.
async function removeSites(domains) {
  const all = S.sites || [];
  const set = new Set(domains);
  const kidsOf = (d) => all.filter((x) => x.parent === d && !set.has(x.domain));
  const parents = domains.filter((d) => kidsOf(d).length);
  let cascade = false;
  if (parents.length) {
    const n = new Set(parents.flatMap((d) => kidsOf(d).map((k) => k.domain))).size;
    const what = domains.length === 1 ? domains[0] : domains.length + " sites";
    const c = await ask("Remove " + what + "?",
      (parents.length === 1 ? parents[0] + " has " : parents.length + " of them have ") + n + " related site" + (n > 1 ? "s" : "") + ". Remove those too?",
      [["all", "Remove with " + n + " related", "danger"], ["one", domains.length === 1 ? "Only this site" : "Only the selected"], ["cancel", "Cancel"]]);
    if (c === "cancel") return false;
    cascade = c === "all";
  } else if (domains.length > 1) {
    const c = await ask("Remove " + domains.length + " sites?", "They will no longer be unblocked.", [["yes", "Remove", "danger"], ["cancel", "Cancel"]]);
    if (c !== "yes") return false;
  }
  try {
    await api("/api/sites", { action: "remove_many", domains, cascade });
    domains.forEach((d) => tree.sel.delete(d));
    toast("Removed");
    await refresh();
    return true;
  } catch (e) { toast(e.message, true); return false; }
}

function siteRow(s, depth, kids) {
  const st = STATUS_TAG[s.status];
  const cb = h("input", { type: "checkbox", checked: tree.sel.has(s.domain) });
  cb.addEventListener("change", () => { cb.checked ? tree.sel.add(s.domain) : tree.sel.delete(s.domain); treeCount(); });
  const caret = kids && kids.length
    ? h("button", { class: "caret" + (tree.closed.has(s.domain) ? "" : " open"), title: "Show or hide related", onclick: () => { tree.closed.has(s.domain) ? tree.closed.delete(s.domain) : tree.closed.add(s.domain); renderSites(true); } })
    : h("span", { class: "caret none" });
  const scan = depth === 0 ? ib("refresh", "Re-test and look for related domains", (e) => startSiteScan([s.domain], false, e.currentTarget)) : null;
  return h("div", { class: "trow d" + depth + (s.status === "open" ? " dim" : "") },
    cb, caret,
    h("span", { class: "dom", title: s.domain + (s.shared ? " · from the shared list" : "") }, s.domain),
    st && (s.status === "open" || s.status === "unreachable") ? h("span", { class: "tag " + st[1] }, st[0]) : null,
    kids && kids.length ? h("span", { class: "muted small" }, kids.length + " related") : null,
    h("span", { class: "grow" }),
    siteActions(s, scan));
}

function treeCount() {
  const n = tree.sel.size;
  $("siteSelCount").textContent = n ? n + " selected" : "Select all";
  $("btnScan").title = n ? "Scan " + n + " selected" : "Scan all sites";
  $("btnDel").disabled = !n;
  $("bulkSeg").hidden = !n;
}

function renderSites(force) {
  const root = $("siteTree");
  if (!force && root.contains(document.activeElement) && document.activeElement.tagName === "SELECT") return; // don't yank a dropdown in use
  const all = (S.sites || []);
  const q = $("siteFilter").value.trim().toLowerCase();
  const byDom = new Map(all.map((s) => [s.domain, s]));
  const kids = new Map();
  const mains = [];
  for (const s of all) {
    if (s.parent && byDom.has(s.parent)) {
      if (!kids.has(s.parent)) kids.set(s.parent, []);
      kids.get(s.parent).push(s);
    } else mains.push(s);
  }
  const rank = { desync: 0, tunnel: 0, "": 1, unreachable: 2, open: 3 };
  const sortKids = (l) => l.sort((a, b) => (rank[a.status || ""] - rank[b.status || ""]) || a.domain.localeCompare(b.domain));
  const out = clear(root);
  let shown = 0;
  for (const m of mains) {
    if (m.hidden) continue;
    let k = sortKids((kids.get(m.domain) || []).filter((x) => !x.hidden));
    if (q && !m.domain.includes(q)) {
      k = k.filter((x) => x.domain.includes(q));
      if (!k.length) continue;
    }
    out.append(siteRow(m, 0, k));
    shown++;
    if (q || !tree.closed.has(m.domain)) for (const c of k) { out.append(siteRow(c, 1, null)); shown++; }
  }
  const hidden = all.filter((s) => s.hidden).length;
  $("sitesEmpty").textContent = shown ? "" : q ? "Nothing matches." : all.length ? "Everything is hidden. Restore sites in Settings." : "No sites yet. Add one above.";
  const allBox = $("siteAll");
  allBox.checked = shown > 0 && [...tree.sel].length >= shown;
  $("btnHideOpen").disabled = !all.some((s) => s.status === "open" && !s.hidden);
  renderHidden(all, hidden);
  treeCount();
  // desync card
  const sel = $("strategy");
  if (!sel.options.length) {
    for (const s of S.strategies) sel.append(h("option", { value: s.id }, s.label));
    sel.addEventListener("change", () => api("/api/settings", { desyncStrategy: sel.value }).then(() => toast("Strategy saved")).catch((e) => toast(e.message, true)));
  }
  if (document.activeElement !== sel) sel.value = S.settings.desyncStrategy;
  $("desyncCard").classList.toggle("hidden", !S.status.desyncAvailable);
  $("desyncState").textContent = S.status.desyncRunning ? "running" : S.settings.desync ? "idle" : "off in Settings";
}

$("btnTune").addEventListener("click", (e) => busy(e.currentTarget, "Tuning…", async () => {
  const out = clear($("tuneOut"));
  out.append(h("div", { class: "result muted" }, "Trying each strategy…"));
  const extra = $("siteDomain").value.trim() ? [$("siteDomain").value.trim()] : [];
  const r = await api("/api/autotune", { extra });
  clear(out).append(h("div", { class: "result" },
    h("div", {}, r.best ? ["Best: ", h("b", {}, r.best)] : "No strategy worked on this network."),
    h("div", { class: "steps" }, r.results.map((x) => h("span", { class: "tag " + (x.error ? "bad" : x.passed === x.total ? "ok" : x.passed ? "warn" : "bad"), title: x.error || x.label }, x.strategy + ": " + (x.error ? "failed to start" : x.passed + "/" + x.total))))));
}));

// ---------- exits ----------
async function loadExits() {
  const list = $("exitList");
  let r;
  try { r = await api("/api/exits"); } catch (e) { clear(list).append(h("div", { class: "muted" }, e.message)); return; }
  clear(list);
  for (const o of r.options) {
    const label = o.name === "Smart-Exit" ? "Automatic" : o.name;
    list.append(h("div", {
      class: "item click" + (o.name === r.now ? " sel" : ""),
      onclick: () => api("/api/exit/select", { name: o.name }).then(() => { toast("Exit: " + label); loadExits(); }).catch((e) => toast(e.message, true)),
    }, h("div", { class: "name" }, label, h("div", { class: "sub" }, o.group ? "group" : o.type)), h("div", { class: "ms " + msClass(o.delay) }, msText(o.delay))));
  }
}
$("btnAuto").addEventListener("click", () => api("/api/exit/select", { name: "Smart-Exit" }).then(() => { toast("Automatic exit"); loadExits(); }).catch((e) => toast(e.message, true)));
$("btnTestAll").addEventListener("click", (e) => busy(e.currentTarget, "Testing…", async () => { await api("/api/exit/test", {}); await loadExits(); }));
$("btnFastest").addEventListener("click", (e) => busy(e.currentTarget, "Measuring…", async () => {
  const out = clear($("fastOut"));
  out.append(h("div", { class: "result muted" }, "Ping-testing every exit, then downloading 4 MB through the five quickest…"));
  try {
    const r = await api("/api/exit/fastest", {});
    clear(out).append(h("div", { class: "result" }, h("div", {}, "Pinned ", h("b", {}, r.best)),
      h("div", { class: "steps" }, r.results.map((x) => h("span", { class: "tag " + (x.name === r.best ? "ok" : "") }, x.name + ": " + (x.error ? "failed" : x.mbps.toFixed(1) + " Mbps / " + x.delay + " ms"))))));
  } catch (err) { clear(out); throw err; }
  await loadExits();
}));

// ---------- sources ----------
function renderSources() {
  $("pnOff").classList.toggle("hidden", !!S.settings.publicNodes);
  if (document.activeElement !== $("regions")) $("regions").value = S.settings.excludeRegions || "";
  const key = JSON.stringify(S.settings.providers);
  if ($("srcList").dataset.key === key) return; // keep test results visible between polls
  $("srcList").dataset.key = key;
  const list = clear($("srcList"));
  for (const p of S.settings.providers || []) {
    const sw = h("label", { class: "switch" }, h("input", { type: "checkbox", checked: p.enabled,
      onchange: () => api("/api/providers", { action: "toggle", name: p.name }).then(() => toast("Saved, reloading")).catch((e) => toast(e.message, true)) }), h("span"));
    list.append(h("div", { class: "item" }, sw,
      h("div", { class: "name" }, p.name, h("div", { class: "sub" }, p.desc || p.url)),
      h("span", { class: "ms none", id: "src-" + p.name }),
      ib("trash", "Remove " + p.name, () => { if (confirm("Remove " + p.name + "?")) api("/api/providers", { action: "remove", name: p.name }).then(refresh).catch((e) => toast(e.message, true)); }, "x")));
  }
}
$("btnTestSrc").addEventListener("click", (e) => busy(e.currentTarget, "Testing…", async () => {
  const r = await api("/api/sources/test", {});
  for (const x of r) {
    const el = document.getElementById("src-" + x.name);
    if (el) { el.textContent = x.ok ? "~" + x.nodes + " nodes · " + x.ms + " ms" : x.status; el.className = "ms " + (x.ok ? "good" : "badv"); }
  }
}));
$("btnAddSrc").addEventListener("click", (e) => busy(e.currentTarget, "Adding…", async () => {
  await api("/api/providers", { action: "add", name: $("srcName").value, url: $("srcUrl").value });
  $("srcName").value = ""; $("srcUrl").value = "";
  toast("Source added");
}));
$("btnRegions").addEventListener("click", (e) => busy(e.currentTarget, "Saving…", async () => { await api("/api/settings", { excludeRegions: $("regions").value }); toast("Saved"); }));

// ---------- settings ----------
const TOGGLES = [
  ["tun", "Whole-device mode", "Covers every app. Needs administrator rights.", (S) => S.platform.full],
  ["desync", "DPI desync", "Unblock sites with no server involved.", (S) => S.status.desyncAvailable],
  ["publicNodes", "Allow volunteer public nodes", "Backup when WARP can't connect. Operators can see sites you visit.", () => true],
  ["notifyFallback", "Notify when the route changes", "Alert me when blocked sites switch between WARP and public nodes.", () => true],
  ["blockAds", "Block ads & trackers", "For the whole device.", () => true],
  ["remoteLists", "Shared blocked-site list", "Keep the community list up to date.", () => true],
  ["autostart", "Start with Windows", "Runs in the tray at logon.", (S) => S.platform.full],
  ["checkUpdates", "Check for updates", "Never installs without asking.", () => true],
];
function renderSettings() {
  const box = $("toggles");
  if (!box.childElementCount) {
    for (const [key, title, desc] of TOGGLES) {
      box.append(h("div", { class: "opt" }, h("div", { class: "txt" }, h("div", {}, title), h("div", { class: "muted small" }, desc)),
        h("label", { class: "switch" }, h("input", { type: "checkbox", id: "tg-" + key,
          onchange: (e) => api("/api/settings", { [key]: e.target.checked }).then(() => toast("Saved")).catch((er) => { toast(er.message, true); refresh(); }) }), h("span"))));
    }
  }
  for (const [key, , , avail] of TOGGLES) {
    const el = $("tg-" + key);
    el.checked = !!S.settings[key];
    el.disabled = !avail(S);
  }
  $("proxyAddr").textContent = "127.0.0.1:" + S.settings.mixedPort;
  if (document.activeElement !== $("port")) $("port").value = S.settings.mixedPort;
  $("warpState").textContent = S.status.warpReady ? "Device registered" : "Not registered";
  $("appVer").textContent = "App " + S.version;
  $("coreVer").textContent = "Mihomo engine " + (S.status.coreVersion || "not installed");
  $("btnUpdApply").classList.toggle("hidden", !(S.update && S.update.available));
}
$("btnCopy").addEventListener("click", () => navigator.clipboard.writeText($("proxyAddr").textContent).then(() => toast("Copied")));
$("btnPort").addEventListener("click", (e) => busy(e.currentTarget, "Saving…", async () => { await api("/api/settings", { mixedPort: parseInt($("port").value, 10) }); toast("Port changed"); }));
$("btnWarp").addEventListener("click", (e) => busy(e.currentTarget, "Registering…", async () => { await api("/api/warp/register", {}); toast("WARP registered"); }));
$("btnUpd").addEventListener("click", (e) => busy(e.currentTarget, "Checking…", async () => {
  const r = await api("/api/update/check", {});
  $("updOut").textContent = r.available ? "Update " + r.latest + " available." : "You're on the latest version (" + (r.latest || r.current) + ").";
}));
$("btnUpdApply").addEventListener("click", (e) => busy(e.currentTarget, "Updating…", async () => { await api("/api/update/apply", {}); toast("Restarting into the new version…"); }));
$("btnCoreUpd").addEventListener("click", (e) => busy(e.currentTarget, "Updating…", async () => { const r = await api("/api/engine/update", {}); toast("Engine " + r.version); }));
$("btnFolder").addEventListener("click", () => api("/api/folder", {}).catch((e) => toast(e.message, true)));
$("btnRetry").addEventListener("click", (e) => busy(e.currentTarget, "Restarting…", () => api("/api/retry", {})));
$("btnQuit").addEventListener("click", () => { if (confirm("Quit LiberationDPI? Protection stops until you start it again.")) api("/api/quit", {}).then(() => window.close()); });
$("btnUninstall").addEventListener("click", () => {
  if (confirm("Uninstall LiberationDPI? This stops it, removes autostart and deletes its data (settings, WARP key, engine).")) {
    api("/api/uninstall", {}).then(() => { document.body.textContent = "LiberationDPI has been uninstalled. You can close this window."; });
  }
});

// ---------- logs ----------
async function loadLogs() {
  try {
    const lines = await api("/api/logs");
    const el = $("logs");
    const atBottom = el.scrollTop + el.clientHeight >= el.scrollHeight - 20;
    el.textContent = lines.join("\n");
    if (atBottom) el.scrollTop = el.scrollHeight;
  } catch (_) { /* ignore */ }
}

// ---------- loop ----------
refresh();
// Poll only while the window is visible, and slowly when nothing is changing.
let pollTimer = 0;
function schedulePoll() {
  clearTimeout(pollTimer);
  if (document.hidden) return;
  const busyNow = (S && S.status && S.status.phase !== "running") || page === "logs" || tree.poll || cat.poll;
  pollTimer = setTimeout(async () => {
    await refresh();
    if (page === "logs") loadLogs();
    schedulePoll();
  }, busyNow ? 3000 : 10000);
}
document.addEventListener("visibilitychange", () => { if (!document.hidden) { refresh(); schedulePoll(); } });

// ---------- catalog ----------
const cat = { cats: [], have: new Set(), sel: new Set(), verdict: new Map(), tags: new Map(), poll: null };
const catVerdictLabel = { open: ["open", ""], desync: ["desync", "ok"], tunnel: ["tunnel", "ok"], unreachable: ["unreachable", "bad"] };

async function loadCatalog() {
  if (cat.cats.length) return renderCatalog();
  const r = await api("/api/catalog");
  cat.cats = r.categories || [];
  cat.have = new Set((r.have || []).map((s) => s.domain));
  renderCatalog();
  const st = await api("/api/catalog/status");
  if (st.running) watchScan();
}

function catVisible(site, c, q) {
  if ($("catHide").checked && cat.have.has(site.domain)) return false;
  return !q || site.domain.includes(q) || site.name.toLowerCase().includes(q) || c.name.toLowerCase().includes(q);
}

function catUpdateCount() {
  $("catCount").textContent = cat.sel.size + " selected";
  $("catScan").disabled = cat.sel.size === 0;
}

function setTag(domain) {
  const el = cat.tags.get(domain);
  if (!el) return;
  const v = cat.verdict.get(domain);
  if (!v) { el.textContent = ""; el.className = "tag"; el.hidden = true; return; }
  const [t, cls] = catVerdictLabel[v] || [v, ""];
  el.hidden = false;
  el.textContent = t;
  el.className = "tag " + cls;
}

function renderCatalog() {
  const q = $("catSearch").value.trim().toLowerCase();
  const list = clear($("catList"));
  cat.tags.clear();
  const open = q ? true : false;
  for (const c of cat.cats) {
    const sites = c.sites.filter((s) => catVisible(s, c, q));
    if (!sites.length) continue;
    const head = h("input", { type: "checkbox", title: "Select this category" });
    const sync = () => { head.checked = sites.every((s) => cat.sel.has(s.domain)); };
    head.addEventListener("click", (e) => e.stopPropagation());
    head.addEventListener("change", () => {
      for (const s of sites) head.checked ? cat.sel.add(s.domain) : cat.sel.delete(s.domain);
      grid.querySelectorAll("input").forEach((i) => (i.checked = head.checked));
      catUpdateCount();
    });
    const grid = h("div", { class: "sitegrid" }, sites.map((s) => {
      const tag = h("span", { class: "tag", hidden: "" });
      cat.tags.set(s.domain, tag);
      const cb = h("input", { type: "checkbox", checked: cat.sel.has(s.domain) });
      cb.addEventListener("change", () => { cb.checked ? cat.sel.add(s.domain) : cat.sel.delete(s.domain); sync(); catUpdateCount(); });
      setTag(s.domain);
      return h("label", { class: cat.have.has(s.domain) ? "have" : "", title: s.domain }, cb,
        h("span", { class: "nm" }, s.name), cat.have.has(s.domain) ? h("span", { class: "tag ok" }, "in list") : tag);
    }));
    sync();
    list.append(h("details", open ? { open: "" } : {}, h("summary", {}, head, c.name, h("span", { class: "n" }, sites.length + " sites")), grid));
  }
  if (!list.firstChild) list.append(h("p", { class: "muted" }, "Nothing matches."));
  catUpdateCount();
}

function visibleDomains() {
  const q = $("catSearch").value.trim().toLowerCase();
  const out = [];
  for (const c of cat.cats) for (const s of c.sites) if (catVisible(s, c, q)) out.push(s.domain);
  return out;
}

function catSummary(st) {
  const out = clear($("catSum"));
  if (!st.results || !st.results.length) return;
  const by = (v) => st.results.filter((x) => x.verdict === v);
  const found = st.results.filter((x) => x.added || x.verdict === "desync" || x.verdict === "tunnel");
  out.append(h("div", { class: "result" },
    h("div", {}, h("b", {}, found.length + " blocked"), " · " + by("open").length + " open · " + by("unreachable").length + " unreachable" +
      (st.covered && st.covered.length ? " · " + st.covered.length + " already in your list" : "") +
      (st.added ? " · " + st.added + " added" : "")),
    found.length ? h("div", { class: "steps" }, found.map((x) => h("span", { class: "tag " + (x.added ? "ok" : "warn") }, x.domain + " · " + x.verdict))) : null,
    by("unreachable").length ? h("div", { class: "muted small", style: "margin-top:8px" }, "Unreachable: down, or blocked on every path right now.") : null));
}

function applyScan(st) {
  for (const r of st.results || []) {
    const d = [...cat.tags.keys()].find((k) => k === r.host || k === r.domain) || r.domain;
    cat.verdict.set(d, r.verdict);
    if (r.added) cat.have.add(r.domain);
    setTag(d);
  }
  const pct = st.total ? Math.round((st.done / st.total) * 100) : 0;
  $("catBar").style.width = pct + "%";
  $("catMsg").textContent = st.running ? "Testing " + st.done + " / " + st.total + (st.current ? " · now " + st.current : "") : (st.error === "stopped" ? "Stopped at " : "Done: ") + st.done + " / " + st.total + " tested.";
  catSummary(st);
}

function watchScan() {
  clearInterval(cat.poll);
  $("catProg").hidden = false;
  $("catScan").hidden = true;
  $("catStop").hidden = false;
  const tick = async () => {
    try {
      const st = await api("/api/catalog/status");
      applyScan(st);
      if (!st.running) {
        clearInterval(cat.poll);
        $("catScan").hidden = false;
        $("catStop").hidden = true;
        if (st.added) toast(st.added + " blocked site" + (st.added > 1 ? "s" : "") + " added");
        refresh();
        if ($("catHide").checked) { /* keep rows visible until the user changes the view */ }
      }
    } catch (e) { clearInterval(cat.poll); toast(e.message, true); }
  };
  cat.poll = setInterval(tick, 1200);
  tick();
}

$("catSearch").addEventListener("input", renderCatalog);
$("catHide").addEventListener("change", renderCatalog);
$("catAll").addEventListener("click", () => { visibleDomains().forEach((d) => cat.sel.add(d)); renderCatalog(); });
$("catNone").addEventListener("click", () => { cat.sel.clear(); renderCatalog(); });
$("catScan").addEventListener("click", async () => {
  if (!cat.sel.size) return;
  cat.verdict.clear();
  cat.tags.forEach((_, d) => setTag(d));
  clear($("catSum"));
  try {
    await api("/api/catalog/scan", { domains: [...cat.sel], add: $("catAdd").checked });
    watchScan();
  } catch (e) { toast(e.message, true); }
});
$("catStop").addEventListener("click", () => api("/api/catalog/cancel", {}).catch((e) => toast(e.message, true)));

// ---------- site scans (tree) ----------
function startSiteScan(domains, all, btn) {
  return busy(btn, "Scanning…", async () => {
    await api("/api/sites/scan", { domains, all });
    watchSiteScan();
  });
}
function watchSiteScan() {
  clearInterval(tree.poll);
  $("siteProg").hidden = false;
  $("btnScanStop").hidden = false;
  $("btnScan").disabled = true;
  const tick = async () => {
    try {
      const st = await api("/api/catalog/status");
      $("siteBar").style.width = (st.total ? Math.round((st.done / st.total) * 100) : 0) + "%";
      $("siteMsg").textContent = st.running ? "Scanning " + st.done + " / " + st.total + (st.current ? " · " + st.current : "") : (st.error === "stopped" ? "Stopped. " : "Done. ") + (st.added ? st.added + " related unblocked." : "");
      if (!st.running) {
        clearInterval(tree.poll);
        $("btnScanStop").hidden = true;
        $("btnScan").disabled = false;
        treeCount();
        await refresh();
        setTimeout(() => { $("siteProg").hidden = true; }, 6000);
      }
    } catch (e) { clearInterval(tree.poll); toast(e.message, true); }
  };
  tree.poll = setInterval(tick, 1200);
  tick();
}
$("btnScan").addEventListener("click", (e) => (tree.sel.size ? startSiteScan([...tree.sel], false, e.currentTarget) : startSiteScan([], true, e.currentTarget)));
$("btnDel").addEventListener("click", () => removeSites([...tree.sel]));
document.querySelectorAll("#siteMenu [data-bulk]").forEach((b) => b.addEventListener("click", async () => {
  $("siteMenu").open = false;
  const kind = b.dataset.bulk, all = S.sites || [];
  const n = kind === "all" ? all.length : all.filter((x) => x.status === kind).length;
  if (!n) return toast("Nothing to remove");
  const label = { open: "sites that are not blocked", unreachable: "unreachable sites", all: "all sites" }[kind];
  const c = await ask("Remove " + n + " " + (kind === "all" ? "sites" : label) + "?", kind === "all" ? "Your whole list goes, including related sites. Shared-list sites can come back only by adding them again." : "Related sites under them stay as their own entries.", [["yes", "Remove", "danger"], ["cancel", "Cancel"]]);
  if (c !== "yes") return;
  try {
    await api("/api/sites", kind === "all" ? { action: "remove_all" } : { action: "remove_status", status: kind });
    tree.sel.clear();
    toast("Removed " + n);
    refresh();
  } catch (e) { toast(e.message, true); }
}));
$("btnScanStop").addEventListener("click", () => api("/api/catalog/cancel", {}).catch((e) => toast(e.message, true)));
$("btnHideOpen").addEventListener("click", () => api("/api/sites", { action: "hide_open" }).then(() => { toast("Unblocked sites hidden. Restore them in Settings."); refresh(); }).catch((e) => toast(e.message, true)));
$("siteAll").addEventListener("change", (e) => {
  tree.sel.clear();
  if (e.target.checked) document.querySelectorAll("#siteTree .trow .dom").forEach((d) => tree.sel.add(d.textContent));
  renderSites(true);
});

$("siteFilter").addEventListener("input", () => { tree.sel.clear(); renderSites(true); });
document.querySelectorAll("#bulkSeg [data-bm]").forEach((b) => b.addEventListener("click", async () => {
  const list = [...tree.sel];
  try {
    for (const domain of list) await api("/api/sites", { action: "method", domain, method: b.dataset.bm });
    toast("Updated " + list.length);
  } catch (e) { toast(e.message, true); }
  refresh();
}));

// ---------- quick fix (Home) ----------
$("btnFix").addEventListener("click", (e) => diagnose($("fixDomain"), e.currentTarget, $("fixOut")));
$("fixDomain").addEventListener("keydown", (e) => { if (e.key === "Enter") $("btnFix").click(); });

// ---------- my servers ----------
async function loadNodes() {
  const list = $("nodeList");
  let nodes;
  try { nodes = await api("/api/nodes"); } catch (e) { toast(e.message, true); return; }
  clear(list);
  for (const n of nodes) {
    list.append(h("div", { class: "item" },
      h("div", { class: "name" }, n.name, h("div", { class: "sub" }, n.type + " · " + n.server + ":" + n.port)),
      ib("trash", "Remove " + n.name, async () => {
        if ((await ask("Remove " + n.name + "?", "You will need the link again to add it back.", [["yes", "Remove", "danger"], ["cancel", "Cancel"]])) !== "yes") return;
        try { await api("/api/nodes", { action: "remove", name: n.name }); loadNodes(); } catch (e) { toast(e.message, true); }
      }, "x")));
  }
  if (!nodes.length) list.append(h("p", { class: "muted small" }, "No servers yet. WARP is used."));
}
$("btnAddNode").addEventListener("click", (e) => busy(e.currentTarget, "Adding…", async () => {
  const r = await api("/api/nodes", { action: "add", text: $("nodeText").value });
  $("nodeMsg").textContent = (r.errors && r.errors.length) ? r.errors.join(" · ") : "Stored encrypted on this computer.";
  if (r.added) { $("nodeText").value = ""; toast("Added " + r.added); loadNodes(); }
}));

// ---------- hidden sites (Settings) ----------
function renderHidden(all, count) {
  $("hiddenCard").classList.toggle("hidden", !count);
  if (!count) return;
  const list = clear($("hiddenList"));
  for (const s of all.filter((x) => x.hidden)) {
    list.append(h("label", { class: "check vis" }, h("input", { type: "checkbox", checked: false,
      onchange: () => api("/api/sites", { action: "show", domain: s.domain }).then(() => { toast("Shown on Sites"); refresh(); }).catch((e) => toast(e.message, true)) }),
      s.domain, s.status ? h("span", { class: "tag " + (STATUS_TAG[s.status] || ["", ""])[1] }, s.status) : null));
  }
}
$("btnShowAll").addEventListener("click", () => api("/api/sites", { action: "show_all" }).then(() => { toast("All sites shown"); refresh(); }).catch((e) => toast(e.message, true)));
$("btnPnOn").addEventListener("click", () => api("/api/settings", { publicNodes: true }).then(() => { toast("Public nodes allowed"); refresh(); }).catch((e) => toast(e.message, true)));

// ---------- browser extension ----------
async function loadExt() {
  try {
    const r = await api("/api/ext");
    const k = r.key.replace(/(.{8})/g, "$1 ").trim();
    $("extKey").textContent = k;
    const ago = r.seen ? Math.max(0, Math.round((Date.now() - new Date(r.seen)) / 1000)) : null;
    $("extState").textContent = ago === null ? "Not connected yet" : ago < 120 ? "Connected" : "Last used " + Math.round(ago / 60) + " min ago";
  } catch (e) { $("extState").textContent = e.message; }
}
$("btnExtInstall").addEventListener("click", (e) => busy(e.currentTarget, "Preparing…", async () => {
  await api("/api/ext/install", {});
  $("extSteps").classList.remove("hidden");
  await loadExt();
}));
$("btnExtCopy").addEventListener("click", () => navigator.clipboard.writeText($("extKey").textContent.replace(/\s/g, "")).then(() => toast("Copied")));
$("btnExtReset").addEventListener("click", async () => {
  if ((await ask("Make a new pairing code?", "Browsers paired with the old code will need the new one.", [["yes", "New code", "danger"], ["cancel", "Cancel"]])) !== "yes") return;
  try { await api("/api/ext/reset", {}); toast("New code"); loadExt(); } catch (e) { toast(e.message, true); }
});
hydrateIcons();

schedulePoll();
