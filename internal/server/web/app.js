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
  const old = btn.textContent;
  btn.disabled = true;
  btn.textContent = label;
  try { return await fn(); } catch (e) { toast(e.message, true); } finally { btn.disabled = false; btn.textContent = old; refresh(); }
}

function msClass(ms) { return !ms ? "none" : ms < 300 ? "good" : ms < 800 ? "mid" : "badv"; }
function msText(ms) { return ms ? ms + " ms" : "—"; }

// ---------- navigation ----------
let page = "home";
document.querySelectorAll(".nav").forEach((b) => b.addEventListener("click", () => show(b.dataset.page)));
function show(p) {
  page = p;
  document.querySelectorAll(".nav").forEach((b) => b.classList.toggle("active", b.dataset.page === p));
  document.querySelectorAll(".page").forEach((s) => s.classList.toggle("active", s.id === "page-" + p));
  if (p === "exits") loadExits();
  if (p === "logs") loadLogs();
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
const MODE_HELP = {
  smart: "Smart: only the sites in your list are unblocked; everything else uses your normal connection at full speed.",
  global: "Global: all traffic leaves through the exit. Slower, and community nodes would see every site you visit.",
  off: "Off: nothing is changed; your connection is untouched.",
};

function render() {
  const st = S.status, set = S.settings;
  $("ver").textContent = "v" + S.version.replace(/^v/, "");
  // hero
  const phase = set.mode === "off" ? "stopped" : st.phase;
  $("shield").className = "shield " + phase;
  $("phaseTitle").textContent = PHASE[phase] || phase;
  $("phaseMsg").textContent = phase === "running" ? routeSummary(st) : st.message;
  document.querySelectorAll("#modeSeg button").forEach((b) => b.classList.toggle("on", b.dataset.mode === set.mode));
  $("modeHelp").textContent = MODE_HELP[set.mode];
  renderBanners();
  renderLadder();
  $("route").textContent = st.route && st.route.length ? st.route[st.route.length - 1] : "—";
  $("routeDetail").textContent = st.route && st.route.length
    ? st.route.join(" → ") + (st.exitDelay ? " · " + st.exitDelay + " ms" : "") + (st.nodes ? " · " + st.nodes + " community nodes loaded" : "")
    : (set.mode === "off" ? "Protection is off." : "Waiting for the engine…");
  renderSites();
  renderSources();
  renderSettings();
}

function routeSummary(st) {
  const parts = [];
  parts.push(st.tunActive ? "Whole device" : "Browser proxy mode");
  if (st.desyncRunning) parts.push("desync on");
  if (st.route && st.route.length) parts.push("exit: " + st.route[st.route.length - 1]);
  return parts.join(" · ");
}

function banner(kind, text, ...actions) {
  return h("div", { class: "banner " + kind }, h("div", { class: "grow" }, text), ...actions);
}

function renderBanners() {
  const b = clear($("banners")), st = S.status;
  if (st.legacy) {
    b.append(banner("warn", "The old LiberationDPI script (C:\\mihomo) is still installed and may block port " + S.settings.mixedPort + ".",
      h("button", { class: "btn", onclick: (e) => busy(e.target, "Removing…", () => api("/api/legacy/cleanup", {}).then(() => toast("Old install removed"))) }, "Remove it")));
  }
  if (st.pending) {
    b.append(banner("bad",
      h("span", {}, "GitHub publishes no checksum for ", h("b", {}, st.pending.name), ", so it can't be verified automatically. Its SHA-256 is ",
        h("code", {}, st.pending.sha256), ". Trust it only if that matches a hash you can check yourself (for example on VirusTotal)."),
      h("button", { class: "btn", onclick: (e) => busy(e.target, "Installing…", () => api("/api/trust", st.pending)) }, "Trust & install")));
  }
  if (st.phase === "error" && !st.pending && S.settings.mode !== "off") {
    b.append(banner("bad", st.message, h("button", { class: "btn", onclick: (e) => busy(e.target, "Retrying…", () => api("/api/retry", {})) }, "Retry")));
  }
  for (const w of st.warnings || []) b.append(banner("warn", w));
  if (st.onCommunity && S.settings.mode !== "off") {
    b.append(banner("warn", "Blocked sites are going through volunteer community nodes right now. Avoid logging in to banking or primary email through them."));
  }
  if (!st.admin && S.platform.full) {
    b.append(banner("info", "Running without administrator rights: whole-device mode and DPI desync are unavailable."));
  }
  if (S.update && S.update.available) {
    b.append(banner("info", "LiberationDPI " + S.update.latest + " is available.",
      h("button", { class: "btn primary", onclick: (e) => busy(e.target, "Updating…", () => api("/api/update/apply", {}).then(() => toast("Restarting into the new version…"))) }, "Install update")));
  }
}

function renderLadder() {
  const st = S.status, set = S.settings, L = clear($("ladder"));
  const off = set.mode === "off";
  const desyncSites = (S.sites || []).filter((s) => s.method === "desync").length;
  const last = st.route && st.route.length ? st.route[st.route.length - 1] : "";
  const steps = [
    { t: "1 · Direct", d: "Everything not in your list uses your normal connection.", on: !off && set.mode !== "global", s: off ? "off" : set.mode === "global" ? "global mode: skipped" : "active" },
    { t: "2 · DPI desync", d: "Reshapes your own packets so the ISP can't read the site name. Private, no server.",
      on: st.desyncRunning, s: !st.desyncAvailable ? "needs Windows x64" : !set.desync ? "disabled" : st.desyncRunning ? desyncSites + " site(s) · " + st.desyncStrategy : desyncSites ? "starting…" : "no desync sites yet" },
    { t: "3 · Cloudflare WARP", d: "Encrypted tunnel to Cloudflare. One accountable operator.",
      on: !off && last.startsWith("WARP"), s: !set.warp ? "disabled" : !st.warpReady ? "not registered" : last.startsWith("WARP") ? "in use · " + last : "standby" },
    { t: "4 · Community nodes", d: "Volunteer servers. Last resort; operators can see sites you visit.",
      on: !off && st.onCommunity, bad: st.onCommunity, s: st.onCommunity ? "in use · " + last : st.nodes ? "standby · " + st.nodes + " nodes" : "standby" },
  ];
  for (const x of steps) {
    L.append(h("div", { class: "step " + (x.bad ? "bad" : x.on ? "on" : "idle") }, h("div", { class: "t" }, x.t), h("div", { class: "d" }, x.d), h("div", { class: "s" }, "● " + x.s)));
  }
}

// ---------- mode ----------
document.querySelectorAll("#modeSeg button").forEach((b) =>
  b.addEventListener("click", async () => {
    try { await api("/api/settings", { mode: b.dataset.mode }); toast("Mode: " + b.textContent); } catch (e) { toast(e.message, true); }
    setTimeout(refresh, 300);
  }));

// ---------- diagnose ----------
function verdictTag(v) {
  return { open: ["Not blocked", "ok"], desync: ["Fixed by desync", "ok"], tunnel: ["Needs tunnel", "warn"], unreachable: ["Unreachable", "bad"] }[v] || [v, ""];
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
    h("div", { class: "small" }, h("b", {}, title), " ", added + " unblocked" + (open ? ", " + open + " already open" : "")),
    h("div", { class: "steps" }, shown.map((x) => h("span", {
      class: "tag " + (x.added ? "ok" : x.verdict === "unreachable" ? "bad" : "warn"),
      title: x.verdict === "unreachable" ? "Not reachable on any path, so it was skipped (likely tracking or a dead host)" : x.host,
    }, x.domain + " · " + (x.verdict === "unreachable" ? "skipped" : x.verdict)))));
}
function renderDiag(out, d) {
  const [label, cls] = verdictTag(d.verdict);
  clear(out).append(h("div", { class: "result" },
    h("div", {}, h("b", {}, d.domain), h("span", { class: "tag " + cls }, label), d.added ? h("span", { class: "tag ok" }, "added") : null),
    h("div", { class: "muted small" }, d.summary),
    h("div", { class: "steps" }, stepTag("Direct", d.direct), stepTag("Desync" + (d.strategy ? " (" + d.strategy + ")" : ""), d.desync), stepTag("Tunnel", d.tunnel)),
    relatedBlock(d.related, "Related domains it needs:")));
}
async function diagnose(input, btn, out) {
  const domain = input.value.trim();
  if (!domain) return toast("Type a domain first", true);
  clear(out).append(h("div", { class: "result muted" }, "Testing " + domain + " directly, then with desync, then through the tunnel… (up to a minute)"));
  await busy(btn, "Testing…", async () => {
    const d = await api("/api/diagnose", { domain, add: true });
    renderDiag(out, d);
    input.value = "";
  });
}
async function findRelated(domain, btn) {
  const out = clear($("diagOut"));
  out.append(h("div", { class: "result muted" }, "Scanning " + domain + " for the domains it loads, then testing each… (up to a minute)"));
  await busy(btn, "Scanning…", async () => {
    try {
      const r = await api("/api/related", { domain });
      clear(out).append(h("div", { class: "result" }, relatedBlock(r.results, "Related to " + domain + ":") || h("div", { class: "muted small" }, "No new domains found: everything it loads is already covered or open.")));
    } catch (e) { clear(out); throw e; }
  });
}
$("btnLearn").addEventListener("click", (e) => {
  const secs = parseInt($("learnSecs").value, 10);
  const out = clear($("learnOut")), state = $("learnState");
  let left = secs;
  state.textContent = "Recording… open the blocked site now (" + left + " s)";
  const timer = setInterval(() => { left--; state.textContent = left > 0 ? "Recording… open the blocked site now (" + left + " s)" : "Testing the domains it found…"; if (left <= 0) clearInterval(timer); }, 1000);
  busy(e.target, "Learning…", async () => {
    try {
      const r = await api("/api/learn", { seconds: secs });
      clearInterval(timer);
      state.textContent = "Saw " + r.seen + " domains.";
      out.append(h("div", { class: "result" }, relatedBlock(r.results, "Result:") || h("div", { class: "muted small" }, "Nothing new needed unblocking.")));
    } catch (err) { clearInterval(timer); state.textContent = ""; throw err; }
  });
});
$("btnQuick").addEventListener("click", (e) => diagnose($("quickDomain"), e.target, $("quickOut")));
$("btnDiag").addEventListener("click", (e) => diagnose($("siteDomain"), e.target, $("diagOut")));
$("quickDomain").addEventListener("keydown", (e) => { if (e.key === "Enter") $("btnQuick").click(); });
$("siteDomain").addEventListener("keydown", (e) => { if (e.key === "Enter") $("btnDiag").click(); });
$("btnAddSite").addEventListener("click", (e) => busy(e.target, "Adding…", async () => {
  await api("/api/sites", { action: "add", domain: $("siteDomain").value, method: $("siteMethod").value });
  $("siteDomain").value = "";
  toast("Added");
}));

$("btnSpeed").addEventListener("click", (e) => busy(e.target, "Testing…", async () => {
  $("speedOut").textContent = "";
  const r = await api("/api/speed", {});
  $("speedOut").textContent = r.mbps.toFixed(1) + " Mbps through the exit";
}));

// ---------- sites ----------
function renderSites() {
  const body = document.querySelector("#siteTable tbody");
  if (body.contains(document.activeElement)) return; // don't yank a dropdown the user is using
  const tb = clear(body);
  const desyncOK = S.status.desyncAvailable && S.settings.desync;
  for (const s of S.sites || []) {
    const sel = h("select", {
      onchange: (e) => api("/api/sites", { action: "method", domain: s.domain, method: e.target.value }).then(() => toast("Updated")).catch((er) => toast(er.message, true)),
    }, h("option", { value: "tunnel", selected: s.method === "tunnel" }, "Tunnel"),
      h("option", { value: "desync", selected: s.method === "desync", disabled: !desyncOK }, "Desync"));
    tb.append(h("tr", {},
      h("td", {}, s.domain, s.shared ? h("span", { class: "tag", title: "From the shared list in the LiberationDPI repo" }, "shared") : null),
      h("td", {}, sel),
      h("td", { class: "row gap" },
        h("button", { class: "btn", onclick: (e) => { $("siteDomain").value = s.domain; diagnose($("siteDomain"), e.target, $("diagOut")); } }, "Re-test"),
        h("button", { class: "btn", title: "Scan this site's page for the other domains it loads and unblock them", onclick: (e) => findRelated(s.domain, e.target) }, "Find related"),
        h("button", { class: "btn", onclick: () => api("/api/sites", { action: "remove", domain: s.domain }).then(() => { toast("Removed"); refresh(); }).catch((er) => toast(er.message, true)) }, "Remove"))));
  }
  $("sitesEmpty").textContent = (S.sites || []).length ? "" : "No sites yet. Diagnose one above.";
  // desync card
  const sel = $("strategy");
  if (!sel.options.length) {
    for (const s of S.strategies) sel.append(h("option", { value: s.id }, s.label));
    sel.addEventListener("change", () => api("/api/settings", { desyncStrategy: sel.value }).then(() => toast("Strategy saved")).catch((e) => toast(e.message, true)));
  }
  if (document.activeElement !== sel) sel.value = S.settings.desyncStrategy;
  $("desyncCard").classList.toggle("hidden", !S.status.desyncAvailable);
  $("desyncHead").classList.toggle("hidden", !S.status.desyncAvailable);
  $("desyncState").textContent = S.status.desyncRunning ? "running" : S.settings.desync ? "idle (no desync sites)" : "disabled in Settings";
}

$("btnTune").addEventListener("click", (e) => busy(e.target, "Tuning…", async () => {
  const out = clear($("tuneOut"));
  out.append(h("div", { class: "result muted" }, "Trying each strategy against your desync sites…"));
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
    const label = o.name === "Smart-Exit" ? "Automatic (WARP → fastest node)" : o.name;
    list.append(h("div", {
      class: "item click" + (o.name === r.now ? " sel" : ""),
      onclick: () => api("/api/exit/select", { name: o.name }).then(() => { toast("Exit: " + label); loadExits(); }).catch((e) => toast(e.message, true)),
    }, h("div", { class: "name" }, label, h("div", { class: "sub" }, o.group ? "group" : o.type)), h("div", { class: "ms " + msClass(o.delay) }, msText(o.delay))));
  }
}
$("btnAuto").addEventListener("click", () => api("/api/exit/select", { name: "Smart-Exit" }).then(() => { toast("Automatic exit"); loadExits(); }).catch((e) => toast(e.message, true)));
$("btnTestAll").addEventListener("click", (e) => busy(e.target, "Testing…", async () => { await api("/api/exit/test", {}); await loadExits(); }));
$("btnFastest").addEventListener("click", (e) => busy(e.target, "Measuring…", async () => {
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
      h("button", { class: "btn", onclick: () => { if (confirm("Remove " + p.name + "?")) api("/api/providers", { action: "remove", name: p.name }).then(refresh).catch((e) => toast(e.message, true)); } }, "Remove")));
  }
}
$("btnTestSrc").addEventListener("click", (e) => busy(e.target, "Testing…", async () => {
  const r = await api("/api/sources/test", {});
  for (const x of r) {
    const el = document.getElementById("src-" + x.name);
    if (el) { el.textContent = x.ok ? "~" + x.nodes + " nodes · " + x.ms + " ms" : x.status; el.className = "ms " + (x.ok ? "good" : "badv"); }
  }
}));
$("btnAddSrc").addEventListener("click", (e) => busy(e.target, "Adding…", async () => {
  await api("/api/providers", { action: "add", name: $("srcName").value, url: $("srcUrl").value });
  $("srcName").value = ""; $("srcUrl").value = "";
  toast("Source added");
}));
$("btnRegions").addEventListener("click", (e) => busy(e.target, "Saving…", async () => { await api("/api/settings", { excludeRegions: $("regions").value }); toast("Saved"); }));

// ---------- settings ----------
const TOGGLES = [
  ["tun", "Whole-device mode", "Covers every app, not just one browser (TUN). Needs administrator rights.", (S) => S.platform.full],
  ["desync", "DPI desync tier", "Unblock sites without any third-party server where possible (GoodbyeDPI).", (S) => S.status.desyncAvailable],
  ["warp", "Cloudflare WARP tier", "Prefer Cloudflare over community nodes for tunneled sites.", () => true],
  ["blockAds", "Block ads & trackers", "Drops known ad domains for the whole device.", () => true],
  ["remoteLists", "Use the shared blocked-site list", "Keeps a community list of blocked sites up to date from the LiberationDPI repo.", () => true],
  ["autostart", "Start with Windows", "Starts in the tray at logon (no UAC prompt).", (S) => S.platform.full],
  ["notifyFallback", "Warn when using community nodes", "Notify me when WARP fails and volunteer servers take over.", () => true],
  ["checkUpdates", "Check for updates daily", "Only checks; never installs without asking.", () => true],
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
$("btnPort").addEventListener("click", (e) => busy(e.target, "Saving…", async () => { await api("/api/settings", { mixedPort: parseInt($("port").value, 10) }); toast("Port changed"); }));
$("btnWarp").addEventListener("click", (e) => busy(e.target, "Registering…", async () => { await api("/api/warp/register", {}); toast("WARP registered"); }));
$("btnUpd").addEventListener("click", (e) => busy(e.target, "Checking…", async () => {
  const r = await api("/api/update/check", {});
  $("updOut").textContent = r.available ? "Update " + r.latest + " available." : "You're on the latest version (" + (r.latest || r.current) + ").";
}));
$("btnUpdApply").addEventListener("click", (e) => busy(e.target, "Updating…", async () => { await api("/api/update/apply", {}); toast("Restarting into the new version…"); }));
$("btnCoreUpd").addEventListener("click", (e) => busy(e.target, "Updating…", async () => { const r = await api("/api/engine/update", {}); toast("Engine " + r.version); }));
$("btnFolder").addEventListener("click", () => api("/api/folder", {}).catch((e) => toast(e.message, true)));
$("btnRetry").addEventListener("click", (e) => busy(e.target, "Restarting…", () => api("/api/retry", {})));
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
setInterval(() => {
  refresh();
  if (page === "logs") loadLogs();
}, 3000);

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
    by("unreachable").length ? h("div", { class: "muted small", style: "margin-top:8px" }, "Unreachable means it failed on every path: the site may be down, or blocked too hard for every exit right now.") : null));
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
