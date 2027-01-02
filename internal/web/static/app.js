// Copy buttons: <button data-copy="id of the element to copy">
document.addEventListener("click", async (event) => {
  const button = event.target.closest("button[data-copy]");
  if (!button) return;
  const source = document.getElementById(button.dataset.copy);
  const label = button.textContent;
  try {
    await navigator.clipboard.writeText(source.textContent);
    button.textContent = "Copied";
  } catch {
    // The clipboard needs HTTPS or localhost. Select the text instead.
    getSelection().selectAllChildren(source);
    button.textContent = "Press Ctrl+C to copy";
  }
  setTimeout(() => { button.textContent = label; }, 2000);
});

// Reload the message list when the server reports a change. Wait while the
// user types or has a menu open, so that nothing is lost.
const live = document.getElementById("live");
if (live) {
  let pending = false;
  let running = false;
  const busy = () => document.activeElement?.id === "q" || live.querySelector("details[open]");
  const refresh = async () => {
    if (!pending || running || busy()) return;
    pending = false;
    running = true;
    try {
      const response = await fetch(location.href);
      if (response.redirected || !response.ok) { location.reload(); return; }
      const page = new DOMParser().parseFromString(await response.text(), "text/html");
      const focused = document.activeElement?.getAttribute("href");
      live.replaceChildren(...page.getElementById("live").childNodes);
      if (focused) live.querySelector(`a[href="${CSS.escape(focused)}"]`)?.focus();
    } catch {
      pending = true; // the server is not reachable, try again later
    } finally {
      running = false;
    }
  };
  const source = new EventSource(live.dataset.events);
  source.onmessage = () => { pending = true; refresh(); };
  // A new connection may have missed changes.
  source.onopen = () => { pending = true; refresh(); };
  setInterval(refresh, 1000);
}
