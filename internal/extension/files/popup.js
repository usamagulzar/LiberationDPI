const $ = (s) => document.querySelector(s);
const app = $("#app"), power = $("#power");
const ICON = {
  power: '<svg viewBox="0 0 24 24"><path d="M12 3v9"/><path d="M6.4 6.6a8 8 0 1 0 11.2 0"/></svg>',
  wand: '<svg viewBox="0 0 24 24"><path d="m4 20 11-11"/><path d="m14 4 1 2 2 1-2 1-1 2-1-2-2-1 2-1z"/><path d="m19 12 .6 1.4L21 14l-1.4.6L19 16l-.6-1.4L17 14l1.4-.6z"/></svg>',
  tunnel: '<svg viewBox="0 0 24 24"><path d="M3 18a9 9 0 0 1 18 0"/><path d="M7 18a5 5 0 0 1 10 0"/><path d="M12 18v-3"/></svg>',
  shield: '<svg viewBox="0 0 24 24"><path d="M12 3 5 6v6c0 4.500 3 7.500 7 9 4-1.500 7-4.500 7-9V6z"/></svg>',
  off: '<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="8"/><path d="m6.3 6.3 11.4 11.4"/></svg>',
  desync: '<svg viewBox="0 0 24 24"><path d="M4 8h10"/><path d="M4 16h16"/><path d="m16 5 4 3-4 3"/></svg>',
  reload: '<svg viewBox="0 0 24 24"><path d="M20 12a8 8 0 1 1-2.3-5.7"/><path d="M20 4v5h-5"/></svg>',
};
const h = (tag, attrs = {}, ...kids) => {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "html") e.innerHTML = v; // only ever given the constant icons above
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (v !== false && v != null) e.setAttribute(k, v === true ? "" : v);
  }
  for (const c of kids.flat()) if (c != null && c !== "") e.append(c.nodeType ? c : document.createTextNode(c));
  return e;
};
const iconBtn = (name, title, on, extra = {}) => h("button", { class: "icon", title, "aria-label": title, html: ICON[name], onclick: on, ...extra });

let tab = null, data = { page: "", hosts: {}, heal: null }, status = null;
let verdicts = {}, busy = false, error = "", query = "", auto = false, access = true, stamp = "";
const opened = { passed: false };

const statusPath = () => "/ext/status?hosts=" + encodeURIComponent(Object.keys(data.hosts).join(",")) + "&page=" + encodeURIComponent(data.page || "");

async function fetchTab() {
  const t = await chrome.runtime.sendMessage({ type: "tab", tabId: tab.id });
  if (!t.page && tab.url) { try { t.page = new URL(tab.url).hostname; } catch {} }
  return t;
}

async function load() {
  [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  if (!tab) return;
  auto = !!(await chrome.storage.local.get("auto")).auto;
  if (chrome.permissions) access = await chrome.permissions.contains({ origins: ["<all_urls>"] }).catch(() => true);
  data = await fetchTab();
  try {
    status = await call(statusPath());
    render();
  } catch (e) { fail(e); }
}

// Live view: repaint only when something changed.
async function tick() {
  if (!status || busy) return;
  try {
    const next = await fetchTab();
    const s = JSON.stringify(next);
    if (s === stamp) return;
    stamp = s;
    data = next;
    status = await call(statusPath());
    render();
  } catch {}
}
setInterval(tick, 1200);

function fail(e) {
  status = null;
  power.hidden = true;
  if (e.code === "badkey") return pairScreen(e.message);
  app.replaceChildren(h("div", { class: "empty" },
    h("p", {}, e.code === "noapp" ? "LiberationDPI isn't running." : e.message),
    h("p", { class: "small" }, "Start it from the Start menu, then try again."),
    h("button", { class: "primary", onclick: load }, "Try again")));
}

function pairScreen(msg) {
  const inp = h("input", { placeholder: "Pairing code", spellcheck: "false", autocomplete: "off" });
  app.replaceChildren(h("div", { class: "sec" },
    h("p", {}, msg && msg !== "Not paired yet." ? msg : "Connect this extension to the app."),
    h("p", { class: "muted small" }, "In LiberationDPI open Settings → Browser extension and copy the pairing code."),
    inp,
    h("button", { class: "primary", onclick: async () => {
      const key = inp.value.replace(/[\s-]/g, "").toLowerCase();
      if (!/^[0-9a-f]{32}$/.test(key)) { inp.style.borderColor = "var(--bad)"; return; }
      await chrome.storage.local.set({ key });
      load();
    } }, "Connect")));
}

async function run(fn) {
  if (busy) return;
  busy = true; error = ""; render();
  try { await fn(); } catch (e) { if (e.code === "noapp" || e.code === "badkey") { busy = false; return fail(e); } error = e.message; }
  busy = false;
  try { status = await call(statusPath()); } catch {}
  render();
}

const setMode = (mode) => run(async () => { await call("/ext/mode", { mode }); status.mode = mode; });
const test = (hosts) => run(async () => {
  const r = await call("/ext/test", { hosts, add: true, parent: data.page });
  for (const x of r.results) verdicts[x.host] = x.verdict;
});
const manual = (hosts, method) => run(() => call("/ext/add", { hosts, method, parent: data.page }));
const healPage = async () => {
  await chrome.runtime.sendMessage({ type: "heal", tabId: tab.id });
  data.heal = { running: true, step: "Starting…" };
  render();
};

// Sort every host into one group. Hosts set in the app always show, even when
// the page didn't ask for them this time.
function groups() {
  const routed = status.routed || {};
  const g = { failed: [], errors: [], set: [], passed: [] };
  const covered = new Set();
  for (const [host, x] of Object.entries(data.hosts)) {
    const r = routed[host];
    const row = { host, ...x, method: r ? r.method : null, rule: r ? r.domain : host };
    if (r) covered.add(r.domain);
    if (x.fail) g.failed.push(row);
    else if (x.code >= 400) g.errors.push(row);
    else if (r && r.method !== "off") g.set.push(row);
    else g.passed.push(row);
  }
  for (const s of status.sites || []) {
    if (!covered.has(s.domain) && !data.hosts[s.domain]) g.set.push({ host: s.domain, ok: 0, fail: 0, code: 0, method: s.method, rule: s.domain });
  }
  for (const list of Object.values(g)) {
    list.sort((a, b) => b.fail - a.fail || a.host.localeCompare(b.host));
  }
  return g;
}

function row(r) {
  const notes = [];
  if (r.fail) notes.push(`${r.fail} failed · ${r.err}`);
  if (r.code >= 400) notes.push(`site answered ${r.code}`);
  if (r.ok) notes.push(`${r.ok} passed`);
  if (r.rule !== r.host) notes.push(`via ${r.rule}`);
  const v = verdicts[r.host];
  const seg = h("span", { class: "mseg" },
    ...[["off", "Off: leave alone"], ["desync", "DPI: bypass without a server"], ["tunnel", "WARP: send through the tunnel"]].map(([m, t]) =>
      h("button", { class: r.method === m ? "on" : "", title: t, "aria-label": t, disabled: busy, html: ICON[m], onclick: () => r.method !== m && manual([r.host], m) })));
  return h("div", { class: "row" },
    h("div", { class: "name" },
      h("b", { title: r.host }, r.host),
      h("span", { class: "small " + (r.fail ? "bad" : r.code >= 400 ? "warn" : "muted") }, notes.join(" · ") || "not requested")),
    v === "open" || v === "unreachable" ? h("span", { class: "chip " + (v === "open" ? "ok" : "bad") }, v === "open" ? "opens" : "unreachable") : null,
    seg,
    iconBtn("wand", "Auto test", () => test([r.host]), { disabled: busy || status.mode === "off" }));
}

function section(id, title, list, open, action) {
  const shown = list.filter((r) => r.host.includes(query));
  if (!shown.length) return null;
  const isOpen = query ? true : opened[id] ?? open;
  return h("section", {},
    h("div", { class: "bar " + id },
      h("button", { class: "fold" + (isOpen ? " open" : ""), onclick: () => { opened[id] = !isOpen; render(); } },
        h("span", { class: "caret" }), title, h("span", { class: "count" }, String(shown.length))),
      action),
    isOpen ? shown.slice(0, 100).map(row) : null);
}

function healCard(g) {
  const hl = data.heal;
  const broken = g.failed.length + g.errors.filter((r) => r.code === 403 || r.code === 451).length;
  if (hl && hl.running) return h("div", { class: "heal busy" }, h("span", { class: "spin" }), h("div", { class: "grow" }, h("b", {}, "Healing page"), h("div", { class: "muted small" }, hl.step)));
  const res = hl && hl.result;
  let text = broken ? `${broken} host${broken > 1 ? "s" : ""} broken on this page` : "Everything loaded";
  let sub = broken ? "Tests, fixes, reloads and checks. Undoes what doesn't help." : "Something still off? Use the buttons below.";
  if (res) {
    if (res.error) { text = "Heal stopped"; sub = res.error; }
    else {
      text = res.fixed.length ? `Fixed ${res.fixed.length}` : res.left.length ? "Nothing more to fix" : "Page is healthy";
      sub = [res.left.length ? `${res.left.length} still broken (site down, or no route works)` : "All good now", res.undone ? `${res.undone} change${res.undone > 1 ? "s" : ""} undone` : ""].filter(Boolean).join(" · ");
    }
  }
  return h("div", { class: "heal" + (broken ? "" : " ok") },
    h("div", { class: "grow" }, h("b", {}, text), h("div", { class: "muted small" }, sub)),
    h("button", { class: "primary", disabled: busy || !broken || status.mode === "off", onclick: healPage, html: ICON.wand }, "Heal page"));
}

function render() {
  if (!status) return;
  const scroll = $(".list") ? $(".list").scrollTop : 0;
  const searching = document.activeElement && document.activeElement.id === "q";
  power.hidden = false;
  const on = status.mode !== "off";
  power.className = "icon" + (on ? " on" : "");
  power.innerHTML = ICON.power;
  power.onclick = () => setMode(on ? "off" : (localStorage.lastMode || "smart"));
  if (on) localStorage.lastMode = status.mode;

  const seg = h("span", { class: "seg" },
    ...["smart", "global"].map((m) => h("button", { class: status.mode === m ? "on" : "", onclick: () => setMode(m) }, m === "smart" ? "Smart" : "Global")));
  const st = h("div", { class: "status" },
    h("span", { class: "dot " + (!on ? "" : status.phase === "running" ? "on" : "warn") }),
    h("div", { class: "grow" },
      h("b", {}, on ? (status.phase === "running" ? "Protected" : status.message || "Starting…") : "Off"),
      h("div", { class: "muted small" }, on ? (status.exit ? `Node: ${status.exit}${status.exitDelay ? ` · ${status.exitDelay} ms` : ""}` : "Direct / DPI bypass") : "Traffic is not touched")),
    on ? seg : null);

  const g = groups();
  const total = g.failed.length + g.errors.length + g.set.length + g.passed.length;
  const fixAll = g.failed.filter((r) => !r.method || status.routed?.[r.host]?.auto);
  const list = h("div", { class: "list" },
    section("failed", "Failed", g.failed, true, fixAll.length ? iconBtn("tunnel", "Send all failed through WARP", () => manual(fixAll.map((r) => r.host).slice(0, 30), "tunnel"), { disabled: busy }) : null),
    section("errors", "Site errors", g.errors, true),
    section("set", "Set in app", g.set, true),
    section("passed", "Passed", g.passed, false),
    total ? null : h("div", { class: "empty" }, "No requests seen yet. Reload the page."));

  const q = h("input", { id: "q", placeholder: "Filter hosts", value: query, spellcheck: "false", oninput: (e) => { query = e.target.value.trim().toLowerCase(); render(); } });
  const autoBox = h("input", { type: "checkbox", checked: auto, onchange: (e) => { auto = e.target.checked; chrome.storage.local.set({ auto }); } });

  app.replaceChildren(...[
    st,
    access ? null : h("div", { class: "notice" }, h("span", { class: "grow" }, "The extension needs access to sites to see what fails."),
      h("button", { class: "primary", onclick: async () => { access = await chrome.permissions.request({ origins: ["<all_urls>"] }); render(); } }, "Allow")),
    healCard(g),
    error ? h("div", { class: "notice" }, error) : null,
    busy ? h("div", { class: "notice" }, "Working… this can take a few seconds.") : null,
    h("div", { class: "tools" }, q, iconBtn("reload", "Reload page", () => chrome.tabs.reload(tab.id))),
    list,
    h("label", { class: "foot" }, autoBox, "Fix blocked hosts automatically while browsing"),
  ].filter(Boolean));
  list.scrollTop = scroll;
  if (searching) { q.focus(); q.setSelectionRange(q.value.length, q.value.length); }
}

load();
