// Keeps a per-tab tally of which hosts loaded, failed or answered with an
// error, and runs "Heal page". Only host names are kept (never full
// addresses), and they go nowhere but the LiberationDPI app on this computer.
if (typeof importScripts === "function") importScripts("api.js"); // Firefox loads it from the manifest

const IGNORE = /BLOCKED_BY_CLIENT|BLOCKED_BY_RESPONSE|ERR_ABORTED|CACHE_MISS|INSUFFICIENT_RESOURCES|NS_BINDING_ABORTED|NS_ERROR_ABORT/;
// Errors that look like network blocking, safe to test automatically.
const BLOCKISH = /CONNECTION_|TIMED_OUT|SSL_|CERT_|NAME_NOT_RESOLVED|ADDRESS_UNREACHABLE|EMPTY_RESPONSE|QUIC|HTTP2|NET_RESET|NET_TIMEOUT|UNKNOWN_HOST|CONNECTION_REFUSED/;
const MAX_HOSTS = 300;
const FILTER = { urls: ["http://*/*", "https://*/*"] };

const tabs = new Map(); // tabId -> { page, hosts: { host: {ok, fail, err, code} } }
const heals = new Map(); // tabId -> { running, step, result }
const ready = chrome.storage.session
  .get(["tabs", "heals"])
  .then((r) => {
    for (const [k, v] of Object.entries(r.tabs || {})) tabs.set(+k, v);
    for (const [k, v] of Object.entries(r.heals || {})) heals.set(+k, { ...v, running: false });
  })
  .catch(() => {});

let saving = 0;
function save() {
  if (saving) return;
  saving = setTimeout(() => {
    saving = 0;
    chrome.storage.session.set({ tabs: Object.fromEntries(tabs), heals: Object.fromEntries(heals) }).catch(() => {});
  }, 400);
}

// Host names only: IP addresses, localhost and bare names can't be routed by rule.
function hostOf(u) {
  try {
    const h = new URL(u).hostname;
    return h.includes(".") && !h.includes(":") && !/^[\d.]+$/.test(h) ? h : "";
  } catch { return ""; }
}

const geo = (code) => code === 403 || code === 451;
const isBad = (x) => !!x && (x.fail > 0 || x.code >= 400);

function paint(tabId) {
  const t = tabs.get(tabId);
  const all = t ? Object.values(t.hosts) : [];
  const failed = all.filter((x) => x.fail > 0).length;
  const errored = all.filter((x) => !x.fail && x.code >= 400).length;
  const n = failed || errored;
  chrome.action.setBadgeText({ tabId, text: n ? (n > 99 ? "99+" : String(n)) : "" }).catch(() => {});
  if (n) chrome.action.setBadgeBackgroundColor({ tabId, color: failed ? "#ef4444" : "#f59e0b" }).catch(() => {});
}

function note(d, change) {
  const host = hostOf(d.url);
  if (d.tabId < 0 || !host) return;
  ready.then(() => {
    let t = tabs.get(d.tabId);
    if (!t) { t = { page: "", hosts: {} }; tabs.set(d.tabId, t); }
    if (d.type === "main_frame") t.page = host;
    let x = t.hosts[host];
    if (!x) {
      if (Object.keys(t.hosts).length >= MAX_HOSTS) return;
      x = t.hosts[host] = { ok: 0, fail: 0, err: "", code: 0 };
    }
    change(x, host);
    paint(d.tabId);
    save();
  });
}

chrome.webRequest.onBeforeRequest.addListener((d) => {
  if (d.tabId < 0 || d.type !== "main_frame") return;
  ready.then(() => {
    tabs.set(d.tabId, { page: hostOf(d.url), hosts: {} });
    const h = heals.get(d.tabId);
    if (h && !h.running) heals.delete(d.tabId);
    paint(d.tabId);
    save();
  });
}, FILTER);

chrome.webRequest.onCompleted.addListener((d) => note(d, (x) => {
  if (d.statusCode < 400) x.ok++;
  else if (!x.code || geo(d.statusCode)) x.code = d.statusCode;
}), FILTER);

chrome.webRequest.onErrorOccurred.addListener((d) => {
  if (IGNORE.test(d.error)) return;
  note(d, (x, host) => {
    x.fail++;
    x.err = d.error.replace(/^net::(ERR_)?|^NS_ERROR_/, "");
    if (BLOCKISH.test(d.error)) queueAuto(host, d.tabId);
  });
}, FILTER);

chrome.tabs.onRemoved.addListener((id) => { ready.then(() => { tabs.delete(id); heals.delete(id); save(); }); });

// ---------- auto-fix (off unless switched on in the popup) ----------
const tried = new Set();
const queue = new Map(); // host -> page
let autoTimer = 0;
function queueAuto(host, tabId) {
  if (tried.has(host)) return;
  queue.set(host, (tabs.get(tabId) || {}).page || "");
  clearTimeout(autoTimer);
  autoTimer = setTimeout(async () => {
    const { auto } = await chrome.storage.local.get("auto");
    const batch = [...queue].slice(0, 20);
    queue.clear();
    if (!auto || !batch.length) return;
    const byPage = new Map();
    for (const [h, page] of batch) {
      tried.add(h);
      if (!byPage.has(page)) byPage.set(page, []);
      byPage.get(page).push(h);
    }
    for (const [page, hosts] of byPage) {
      try { await call("/ext/test", { hosts, add: true, auto: true, parent: page }); } catch { hosts.forEach((h) => tried.delete(h)); }
    }
  }, 2500);
}

// ---------- heal page ----------
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function reload(tabId) {
  await chrome.tabs.reload(tabId, { bypassCache: true });
  await sleep(800);
  for (let i = 0; i < 40; i++) {
    const t = await chrome.tabs.get(tabId);
    if (t.status === "complete") break;
    await sleep(500);
  }
  await sleep(3000); // late requests
}

const hostsOf = (tabId) => (tabs.get(tabId) || { hosts: {} }).hosts;
const broken = (tabId) => Object.entries(hostsOf(tabId)).filter(([, x]) => x.fail > 0 || geo(x.code)).map(([h]) => h);
const routes = async (hosts, page) =>
  hosts.length ? (await call("/ext/status?hosts=" + encodeURIComponent(hosts.join(",")) + "&page=" + encodeURIComponent(page))).routed || {} : {};

// Test what broke, reload, escalate what is still broken, reload again, and
// take back every change that did not help. Sites set to Off are never touched.
async function heal(tabId) {
  const state = { running: true, step: "", result: null };
  const step = (s) => { state.step = s; heals.set(tabId, state); save(); };
  heals.set(tabId, state);
  try {
    const page = (tabs.get(tabId) || {}).page || "";
    const before = broken(tabId).slice(0, 30);
    if (!before.length) { state.result = { fixed: [], left: [], undone: 0 }; return; }

    step(`Testing ${before.length} broken host${before.length > 1 ? "s" : ""}…`);
    let routed = await routes(before, page);
    const fresh = before.filter((h) => !routed[h] || routed[h].auto);
    if (fresh.length) await call("/ext/test", { hosts: fresh, add: true, auto: true, parent: page });
    step("Reloading to check…");
    await reload(tabId);

    const changed = []; // { host, rule, prev }
    const still = broken(tabId).slice(0, 30);
    routed = await routes(still, page);
    for (const host of still) {
      let r = routed[host];
      if (r && r.auto) r = null;
      if (r && r.method !== "desync") continue; // Off is the user's choice; WARP is the last step
      const rule = r ? r.domain : host;
      if (changed.some((c) => c.rule === rule)) continue;
      changed.push({ host, rule, prev: r ? "desync" : "remove" });
    }
    let undone = 0;
    if (changed.length) {
      step(`Trying WARP for ${changed.length}…`);
      await call("/ext/add", { hosts: changed.map((c) => c.rule), method: "tunnel", parent: page });
      await reload(tabId);
      for (const c of changed) {
        const x = hostsOf(tabId)[c.host];
        if (x && (x.fail > 0 || geo(x.code))) {
          await call("/ext/add", { hosts: [c.rule], method: c.prev, parent: page });
          undone++;
        }
      }
    }
    const left = broken(tabId);
    state.result = { fixed: before.filter((h) => !left.includes(h)), left, undone };
  } catch (e) {
    state.result = { error: e.message || String(e) };
  } finally {
    state.running = false;
    state.step = "";
    save();
  }
}

chrome.runtime.onMessage.addListener((m, sender, reply) => {
  if (!m || sender.id !== chrome.runtime.id) return;
  if (m.type === "tab") {
    ready.then(() => reply({ ...(tabs.get(m.tabId) || { page: "", hosts: {} }), heal: heals.get(m.tabId) || null }));
    return true;
  }
  if (m.type === "heal") {
    ready.then(() => {
      if (!(heals.get(m.tabId) || {}).running) heal(m.tabId);
      reply(true);
    });
    return true;
  }
});
