// Talks to the LiberationDPI app on this computer (127.0.0.1, ports 47831-47840).
const PORTS = Array.from({ length: 10 }, (_, i) => 47831 + i);

async function ping(port) {
  const c = new AbortController();
  const t = setTimeout(() => c.abort(), 700);
  try {
    const r = await fetch(`http://127.0.0.1:${port}/ext/ping`, { signal: c.signal });
    const j = await r.json();
    return j.app === "liberationdpi";
  } catch { return false; } finally { clearTimeout(t); }
}

async function findPort() {
  const { port } = await chrome.storage.local.get("port");
  if (port && (await ping(port))) return port;
  const found = await Promise.all(PORTS.map(async (p) => ((await ping(p)) ? p : 0)));
  const p = found.find(Boolean) || 0;
  if (p) await chrome.storage.local.set({ port: p });
  return p;
}

// call("/ext/status") or call("/ext/mode", {mode: "smart"}).
// Throws {code: "noapp" | "badkey" | "error", message}.
async function call(path, body) {
  const { key } = await chrome.storage.local.get("key");
  if (!key) throw { code: "badkey", message: "Not paired yet." };
  const port = await findPort();
  if (!port) throw { code: "noapp", message: "LiberationDPI isn't running." };
  let r;
  try {
    r = await fetch(`http://127.0.0.1:${port}${path}`, {
      method: body ? "POST" : "GET",
      headers: { Authorization: "Bearer " + key, "Content-Type": "application/json" },
      body: body ? JSON.stringify(body) : undefined,
    });
  } catch {
    await chrome.storage.local.remove("port");
    throw { code: "noapp", message: "LiberationDPI isn't running." };
  }
  if (r.status === 401) throw { code: "badkey", message: "The pairing code is no longer valid." };
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw { code: "error", message: j.error || "Request failed." };
  return j;
}
