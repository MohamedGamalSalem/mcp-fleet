// Copy only text the owner can already see. The page also works without JS.
for (const button of document.querySelectorAll("[data-copy]")) {
  const source = document.getElementById(button.dataset.copy);
  if (!source || !navigator.clipboard) continue;
  button.hidden = false;
  const label = button.textContent;
  let timer;
  button.addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(source.textContent);
      button.textContent = "Copied";
    } catch {
      const selection = window.getSelection();
      selection.selectAllChildren(source);
      button.textContent = "Select and copy";
    }
    clearTimeout(timer);
    timer = setTimeout(() => { button.textContent = label; }, 2000);
  });
}

const statusLabel = document.getElementById("connection");
const approved = document.getElementById("approved");
async function checkConnection() {
  if (document.hidden) return;
  try {
    const response = await fetch("/admin/workspace/status", { cache: "no-store" });
    if (response.redirected) {
      location.replace("/admin");
      return;
    }
    if (!response.ok) throw new Error();
    const state = await response.json();
    statusLabel.textContent = state.online ? "Online" : "Reconnecting";
    statusLabel.className = state.online ? "status ok" : "status warning";
    approved.textContent = state.approved;
  } catch {
    statusLabel.textContent = "Disconnected";
    statusLabel.className = "status warning";
    approved.textContent = "–";
  }
}
window.addEventListener("focus", checkConnection);
setInterval(checkConnection, 5000);
