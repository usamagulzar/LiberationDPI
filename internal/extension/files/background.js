// Collects failed resource loads per tab and shows the count on the icon.
// It only records the address of what failed; nothing is sent anywhere
// except to the LiberationDPI app on this computer, and only when you click.

const IGNORE = new Set([
  "net::ERR_BLOCKED_BY_CLIENT", // ad blockers
  "net::ERR_ABORTED",           // navigations and cancelled loads
  "net::ERR_CACHE_MISS",
  "net::ERR_BLOCKED_BY_RESPONSE",
  "net::ERR_INSUFFICIENT_RESOURCES",
]);
const MAX_URLS = 200;
const tabs = new Map(); // tabId -> { page, urls: { url: error } }
let ready = chrome.storage.session
  .get("tabs")
  .then((r) => { for (const [k, v] of Object.entries(r.tabs || {})) tabs.set(+k, v); })
  .catch(() => {});

function save() {
  chrome.storage.session.set({ tabs: Object.fromEntries(tabs) }).catch(() => {});
}

// Hostnames only: IP addresses, localhost and bare names can't be routed by rule.
function hostOf(u) {
  try {
    const h = new URL(u).hostname;
    return h.includes(".") && !h.includes(":") && !/^[\d.]+$/.test(h) ? h : "";
  } catch { return ""; }
}

function paint(tabId) {
  const t = tabs.get(tabId);
  const n = t ? Object.keys(t.urls).length : 0;
  chrome.action.setBadgeText({ tabId, text: n ? (n > 99 ? "99+" : String(n)) : "" }).catch(() => {});
  if (n) chrome.action.setBadgeBackgroundColor({ tabId, color: "#ef4444" }).catch(() => {});
}

chrome.webRequest.onBeforeRequest.addListener((d) => {
  if (d.tabId < 0 || d.type !== "main_frame") return;
  ready.then(() => {
    tabs.set(d.tabId, { page: hostOf(d.url), urls: {} });
    paint(d.tabId);
    save();
  });
}, { urls: ["http://*/*", "https://*/*"] });

chrome.webRequest.onErrorOccurred.addListener((d) => {
  if (d.tabId < 0 || IGNORE.has(d.error)) return;
  const host = hostOf(d.url);
  if (!host) return;
  ready.then(() => {
    let t = tabs.get(d.tabId);
    if (!t) { t = { page: "", urls: {} }; tabs.set(d.tabId, t); }
    if (d.type === "main_frame") t.page = host;
    if (Object.keys(t.urls).length < MAX_URLS) t.urls[d.url] = d.error;
    paint(d.tabId);
    save();
  });
}, { urls: ["http://*/*", "https://*/*"] });

chrome.tabs.onRemoved.addListener((id) => { ready.then(() => { tabs.delete(id); save(); }); });

chrome.runtime.onMessage.addListener((m, _s, reply) => {
  if (m && m.type === "failed") {
    ready.then(() => reply(tabs.get(m.tabId) || { page: "", urls: {} }));
    return true;
  }
  if (m && m.type === "clear") {
    ready.then(() => { tabs.delete(m.tabId); paint(m.tabId); save(); reply(true); });
    return true;
  }
});
