// Session cookies are shared by tabs, as opposed to query caches and push sockets.
const sessionChangeKey = "webot:session-change";

export function changeSession(destination: string) {
  try {
    localStorage.setItem(sessionChangeKey, String(Date.now()));
  } catch {
    // Storage may be disabled. Reload the current tab in either case.
  }
  window.location.replace(destination);
}

window.addEventListener("storage", (event) => {
  if (event.key === sessionChangeKey) window.location.reload();
});

window.addEventListener("pageshow", (event) => {
  if (event.persisted) window.location.reload();
});
