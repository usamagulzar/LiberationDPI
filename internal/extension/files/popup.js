const $ = (s) => document.querySelector(s);
const app = $("#app"), power = $("#power");
const ICON = {
  power: '<svg viewBox="0 0 24 24"><path d="M12 3v9"/><path d="M6.4 6.6a8 8 0 1 0 11.2 0"/></svg>',
  wand: '<svg viewBox="0 0 24 24"><path d="m4 20 11-11"/><path d="m14 4 1 2 2 1-2 1-1 2-1-2-2-1 2-1z"/><path d="m19 12 .6 1.4L21 14l-1.4.6L19 16l-.6-1.4L17 14l1.4-.6z"/></svg>',
  tunnel: '<svg viewBox="0 0 24 24"><path d="M3 18a9 9 0 0 1 18 0"/><path d="M7 18a5 5 0 0 1 10 0"/><path d="M12 18v-3"/></svg>',
  shield: '<svg viewBox="0 0 24 24"><path d="M12 3 5 6v6c0 4.5 3 7.5 7 9 4-1.5 7-4.5 7-9V6z"/></svg>',
  reload: '<svg viewBox="0 0 24 24"><path d="M20 12a8 8 0 1 1-2.3-5.7"/><path d="M20 4v5h-5"/></svg>',
};
const h = (tag, attrs = {}, ...kids) => {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "html") e.innerHTML = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (v !== false && v != null) e.setAttribute(k, v === true ? "" : v);
  }
  for (const c of kids.flat()) if (c != null) e.append(c.nodeType ? c : document.createTextNode(c));
  return e;
};
const iconBtn = (name, title, on, extra = {}) => h("button", { class: "icon", title, html: ICON[name], onclick: on, ...extra });

let tab = null, page = "", failed = {}, status = null, verdicts = {}, busy = false, reloadHint = false;

function groups() {
  const m = {};
  for (const u of Object.keys(failed)) {
    let host = ""; try { host = new URL(u).hostname; } catch { continue; }
    (m[host] ||= { host, n: 0, err: failed[u] }).n++;
  }
  return Object.values(m).sort((a, b) => b.n - a.n);
}

async function load() {
  [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  const t = tab ? await chrome.runtime.sendMessage({ type: "failed", tabId: tab.id }) : { page: "", urls: {} };
  page = t.page; failed = t.urls || {};
  const hosts = groups().map((g) => g.host).join(",");
  try {
    status = await call("/ext/status" + (hosts ? "?hosts=" + encodeURIComponent(hosts) : ""));
    render();
  } catch (e) { fail(e); }
}

function fail(e) {
  power.hidden = true;
  if (e.code === "badkey") return pairScreen(e.message);
  app.replaceChildren(h("div", { class: "empty" },
    h("p", {}, e.code === "noapp" ? "LiberationDPI isn't running." : e.message),
    h("p", { class: "small" }, "Start it from the Start menu, then reopen this popup."),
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
  busy = true; render();
  try { await fn(); } catch (e) { if (e.code === "noapp" || e.code === "badkey") { busy = false; return fail(e); } verdicts._err = e.message; }
  busy = false;
  try { status = await call("/ext/status?hosts=" + encodeURIComponent(groups().map((g) => g.host).join(","))); } catch {}
  render();
}

const setMode = (mode) => run(async () => { await call("/ext/mode", { mode }); status.mode = mode; });
const test = (hosts) => run(async () => {
  const r = await call("/ext/test", { hosts, add: true, parent: page });
  for (const x of r.results) verdicts[x.host] = x.verdict;
  if (r.results.some((x) => x.added)) reloadHint = true;
});
const manual = (host, method) => run(async () => {
  await call("/ext/add", { hosts: [host], method, parent: page });
  verdicts[host] = method; reloadHint = true;
});

function render() {
  power.hidden = false;
  const on = status.mode !== "off";
  power.className = "icon" + (on ? " on" : "");
  power.onclick = () => setMode(on ? "off" : (localStorage.lastMode || "smart"));
  if (on) localStorage.lastMode = status.mode;

  const seg = h("span", { class: "seg" },
    ...["smart", "global"].map((m) => h("button", { class: status.mode === m ? "on" : "", onclick: () => setMode(m) }, m === "smart" ? "Smart" : "Global")));
  const st = h("div", { class: "status" },
    h("span", { class: "dot " + (!on ? "" : status.phase === "running" ? "on" : "warn") }),
    h("div", { class: "grow" },
      h("b", {}, on ? (status.phase === "running" ? "Protected" : status.message || "Starting…") : "Off"),
      h("div", { class: "muted small" }, on ? (status.exit ? `Node: ${status.exit}${status.exitDelay ? ` · ${status.exitDelay} ms` : ""}` : "Direct / desync") : "Traffic is not touched")),
    on ? seg : "");

  const gs = groups();
  const todo = gs.filter((g) => !status.routed[g.host] && !verdicts[g.host]);
  const bar = h("div", { class: "bar" },
    h("h4", {}, `Failed on this page (${Object.keys(failed).length})`),
    iconBtn("wand", "Auto test all", () => test(todo.map((g) => g.host)), { disabled: busy || !todo.length || !on }),
    iconBtn("reload", "Reload page", () => { reloadHint = false; chrome.tabs.reload(tab.id); window.close(); }));

  const list = h("div", { class: "list" }, gs.length ? gs.map(row) : h("div", { class: "empty" },
    h("div", { html: ICON.shield, style: "color:var(--ok)" }), "Nothing failed on this page."));

  app.replaceChildren(st, bar,
    verdicts._err ? h("div", { class: "notice" }, verdicts._err) : "",
    busy ? h("div", { class: "notice" }, "Working… this can take a few seconds.") : "",
    reloadHint && !busy ? h("div", { class: "notice" }, "Saved in the app. Reload the page in a few seconds to use it.") : "",
    list);
}

function row(g) {
  const routed = status.routed[g.host], v = verdicts[g.host];
  const label = routed ? `via ${routed}` : v === "open" ? "opens fine" : v === "unreachable" ? "unreachable" : v ? `added: ${v}` : "";
  const cls = routed || v === "desync" || v === "tunnel" ? "ok" : v === "unreachable" ? "bad" : v === "open" ? "warn" : "";
  const dis = busy || status.mode === "off";
  return h("div", { class: "row" },
    h("div", { class: "name" }, h("b", { title: g.host }, g.host), h("span", { class: "muted small" }, `${g.n} link${g.n > 1 ? "s" : ""} · ${g.err.replace("net::ERR_", "")}`)),
    label ? h("span", { class: "chip " + cls }, label) : "",
    iconBtn("wand", "Auto test", () => test([g.host]), { disabled: dis }),
    iconBtn("tunnel", "Always tunnel", () => manual(g.host, "tunnel"), { disabled: dis }),
    h("button", { class: "icon", title: "Always desync (bypass DPI)", disabled: dis, onclick: () => manual(g.host, "desync"), html: '<svg viewBox="0 0 24 24"><path d="M4 8h10"/><path d="M4 16h16"/><path d="m16 5 4 3-4 3"/></svg>' }));
}

load();
