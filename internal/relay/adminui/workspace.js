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
