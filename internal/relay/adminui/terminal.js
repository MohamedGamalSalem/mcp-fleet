import {Terminal} from "./xterm.mjs";
import {FitAddon} from "./addon-fit.mjs";

const byId = id => document.getElementById(id);
const pane = byId("terminal-pane");
const device = byId("terminal-device");
const open = byId("open-terminal");
const stop = byId("stop-terminal");
const stage = byId("terminal-stage");
const keys = byId("terminal-keys");
const status = byId("terminal-status");
const feedback = byId("terminal-feedback");
const remaining = byId("terminal-time");
const encoder = new TextEncoder();
const hint = "Shift+Tab for End session · Ctrl+Shift+↓ for terminal keys";
const chunk = 8192;
let current = null;
let verifying = null;

function state(value, text) {
  pane.dataset.state = value;
  byId("terminal-state").textContent = text;
}

function label() {
  byId("terminal-name").textContent = device.selectedOptions[0]?.dataset.name || "No device selected";
  open.disabled = !device.value || !window.fleetAssertion;
}

async function post(action, body, options = {}) {
  const response = await fetch("/admin", {
    method: "POST", credentials: "same-origin", mode: "same-origin", redirect: "error",
    referrerPolicy: "origin", cache: "no-store",
    headers: {"Content-Type":"application/json", "X-Fleet-CSRF":pane.dataset.csrf, "X-Fleet-Terminal":action},
    body: JSON.stringify(body), ...options
  });
  if (!response.ok) throw new Error(String(response.status));
  if (response.status !== 204) return response.json();
}

function reset(title, description, focus = true) {
  state("idle", "Closed");
  stop.hidden = stage.hidden = keys.hidden = true;
  open.hidden = open.disabled = device.disabled = false;
  byId("terminal-refresh").hidden = byId("terminal-message").hidden = false;
  byId("terminal-caption").textContent = title;
  status.textContent = description;
  remaining.textContent = "";
  feedback.textContent = "Open a new session to reconnect.";
  if (focus) open.focus({preventScroll:true});
}

// A ticket lives only in this tab. Drop the emulator and queued input even
// if the network is unavailable. The agent also has an independent timeout.
function end(session, title, message, notify = true, focus = true) {
  if (!session || current !== session) return;
  current = null;
  clearTimeout(session.timer);
  clearInterval(session.clock);
  session.observer?.disconnect();
  session.request?.abort();
  session.queue = [];
  session.term?.dispose();
  stage.replaceChildren();
  reset(title, message, focus);
  if (notify) {
    post("stop", {ticket:session.ticket}, {keepalive:true}).catch(() => {
      if (!current && !verifying) status.textContent = "Connection lost. The agent closes the shell after 20 seconds without contact.";
    });
  }
}

function schedule(session, delay) {
  if (current !== session || session.pending) return;
  clearTimeout(session.timer);
  session.timer = setTimeout(() => poll(session), delay);
}

function input(session, text) {
  if (session !== current || session.waiting) return;
  const bytes = encoder.encode(text);
  if (session.queue.length + bytes.length > 65536) {
    end(session, "Session ended", "Too much input was waiting to send. Check the device before retrying.");
    return;
  }
  for (const b of bytes) session.queue.push(b);
  schedule(session, 0);
}

function sendSize(session) {
  if (current !== session) return;
  const size = session.fit.proposeDimensions();
  if (!size) return;
  const cols = Math.min(500, Math.max(2, size.cols));
  const rows = Math.min(200, Math.max(1, size.rows));
  if (session.term.cols !== cols || session.term.rows !== rows) {
    session.term.resize(cols, rows);
    session.size = {cols, rows};
    schedule(session, 0);
  }
}

function tick(session) {
  const now = performance.now();
  const left = Math.ceil(Math.min(session.expires, session.lastInput + session.idle * 1000) - now);
  if (left <= 0) {
    end(session, "Session ended", "The session timed out. Verify with your passkey to start again.");
    return;
  }
  const seconds = Math.ceil(left / 1000);
  remaining.textContent = "Closes in " + Math.floor(seconds / 60) + ":" + String(seconds % 60).padStart(2, "0");
  if (seconds === 15) feedback.textContent = "This terminal will close in 15 seconds.";
}

// Serialize writes. A lost response retries the exact sequence and byte
// offset, never a new write. No keystrokes are accepted while reconnecting.
async function poll(session) {
  if (current !== session || session.pending) return;
  session.pending = true;
  let request = session.retry;
  if (!request) {
    request = {ticket:session.ticket, offset:session.offset, ...session.size};
    session.size = null;
    if (session.queue.length) {
      request.seq = ++session.sequence;
      request.data = btoa(String.fromCharCode(...session.queue.splice(0, chunk)));
    }
  }
  session.request = new AbortController();
  const deadline = setTimeout(() => session.request.abort(), 5500);
  let delay = 200;
  try {
    const out = await post("poll", request, {signal:session.request.signal});
    if (current !== session) return;
    session.retry = null;
    session.lastSeen = performance.now();
    if (session.waiting) {
      session.waiting = false;
      session.term.options.disableStdin = false;
      state("live", "Connected");
      feedback.textContent = hint;
    }
    if (request.seq) {
      session.lastInput = session.lastSeen;
      feedback.textContent = hint;
    }
    const data = Uint8Array.from(atob(out.data || ""), c => c.charCodeAt(0));
    if (out.next > session.offset + data.length) {
      session.term.reset();
      feedback.textContent = "Some earlier output scrolled out of the device buffer.";
    }
    session.offset = out.next;
    if (data.length) {
      // Wait for the emulator so fast output cannot fill an unbounded queue.
      await new Promise(resolve => session.term.write(data, resolve));
      if (current !== session) return;
    }
    if (out.status !== "running") {
      const message = Number.isInteger(out.exitCode) ? "Exit status " + out.exitCode + "." : "The shell stopped.";
      end(session, "Shell exited", message, false);
      return;
    }
    delay = data.length >= 65536 ? 0 : (data.length || request.data ? 50 : 200);
    tick(session);
  } catch (err) {
    if (current !== session) return;
    const transient = err.name === "TypeError" || err.name === "AbortError" || err.message === "409";
    if (!transient || performance.now() - session.lastSeen >= session.disconnect * 1000) {
      end(session, "Session ended", "Check your sign-in and device connection before opening another terminal.", transient);
      return;
    }
    session.retry = request;
    session.waiting = true;
    session.queue = [];
    session.term.options.disableStdin = true;
    state("waiting", "Reconnecting");
    feedback.textContent = "Input paused. Check the last command when the connection returns.";
    delay = 800;
  } finally {
    clearTimeout(deadline);
    session.pending = false;
    if (!session.waiting && (session.queue.length || session.size)) delay = 0;
    schedule(session, delay);
  }
}

function start(grant) {
  const now = performance.now();
  const session = current = {
    ...grant, expires:now + grant.lifetime * 1000, lastSeen:now, lastInput:now,
    offset:0, sequence:0, queue:[], pending:false
  };
  open.hidden = byId("terminal-message").hidden = true;
  stage.hidden = keys.hidden = stop.hidden = false;
  stop.textContent = "End session";
  const term = session.term = new Terminal({
    cols:90, rows:24, scrollback:1000, screenReaderMode:true, logLevel:"off",
    cursorBlink:false, cursorStyle:"block", fontSize:window.innerWidth < 610 ? 13 : 15,
    fontFamily:'"SFMono-Regular", "Cascadia Mono", Menlo, Consolas, "Liberation Mono", monospace',
    lineHeight:1.25, minimumContrastRatio:4.5,
    theme:{background:"#131719",foreground:"#e9eeec",cursor:"#ff9f65",selectionBackground:"#46615f"},
    linkHandler:{activate() {}}
  });
  // Device text cannot set the browser title, create links or edit a clipboard.
  for (const id of [0, 1, 2, 8, 52]) term.parser.registerOscHandler(id, () => true);
  session.fit = new FitAddon();
  term.loadAddon(session.fit);
  term.open(stage);
  term.textarea.setAttribute("aria-label", "Terminal input for " + device.selectedOptions[0].dataset.name);
  term.textarea.setAttribute("aria-describedby", "terminal-feedback");
  term.textarea.setAttribute("aria-keyshortcuts", "Shift+Tab Control+Shift+ArrowDown");
  term.textarea.setAttribute("autocomplete", "off");
  term.textarea.setAttribute("autocapitalize", "off");
  term.textarea.setAttribute("spellcheck", "false");
  term.attachCustomKeyEventHandler(event => {
    if (event.type === "keydown" && event.ctrlKey && event.shiftKey && event.key === "ArrowDown") {
      event.preventDefault();
      keys.querySelector("button").focus();
      return false;
    }
    if (event.type === "keydown" && event.key === "Tab" && event.shiftKey) {
      event.preventDefault();
      stop.focus();
      return false;
    }
    return true;
  });
  term.onData(data => input(session, data));
  session.observer = new ResizeObserver(() => sendSize(session));
  session.observer.observe(stage);
  sendSize(session);
  state("live", "Connected");
  feedback.textContent = hint;
  tick(session);
  session.clock = setInterval(() => tick(session), 1000);
  term.focus();
  schedule(session, 0);
}

async function connect() {
  if (current || verifying || !device.value) return;
  const controller = verifying = new AbortController();
  const signal = controller.signal;
  device.disabled = open.hidden = byId("terminal-refresh").hidden = true;
  stop.hidden = false;
  stop.textContent = "Cancel";
  stop.focus({preventScroll:true});
  state("waiting", "Verifying");
  byId("terminal-caption").textContent = "Open a shell on " + device.selectedOptions[0].dataset.name + "?";
  status.textContent = "Use your screen lock, phone or security key to open this shell.";
  try {
    const data = await post("begin", {machine:device.value, cols:90, rows:24}, {signal});
    const assertion = await window.fleetAssertion(data.publicKey, signal);
    if (signal.aborted) return;
    const grant = await post("finish", assertion, {signal});
    if (signal.aborted) {
      post("stop", {ticket:grant.ticket}, {keepalive:true}).catch(() => {});
      return;
    }
    start(grant);
  } catch (err) {
    if (signal.aborted) return;
    if (current) {
      end(current, "Session ended", "Couldn’t display the terminal. Use a recent browser and try again.");
      return;
    }
    const messages = {
      "401":"Sign in again and retry with a saved passkey.",
      "403":"Check the device is still available and sign in with a passkey.",
      "409":"This device has an open session. End it in the other tab or wait for it to time out.",
      "429":"Too many attempts. Wait a minute, then try again."
    };
    reset("Terminal didn’t open", messages[err.message] || "Confirmation canceled or unavailable. Try your passkey again.");
  } finally {
    if (verifying === controller) verifying = null;
  }
}

function closeSession(focus) {
  if (verifying) {
    verifying.abort();
    verifying = null;
    reset("Verification canceled", "No terminal was opened.", focus);
  }
  end(current, "Session ended", "This tab no longer controls the device.", true, focus);
}

stage.addEventListener("paste", event => {
  event.preventDefault();
  event.stopImmediatePropagation();
  const text = event.clipboardData?.getData("text/plain") || "";
  if (!current || current.waiting || !text) return;
  if (encoder.encode(text).length > chunk) {
    feedback.textContent = "Paste up to 8 KB at a time.";
    return;
  }
  if (/[\x00-\x1f\x7f]/.test(text) && !confirm("This paste has controls or line breaks that can run commands. Paste it?")) return;
  current.term.paste(text);
}, true);
keys.addEventListener("click", event => {
  const key = event.target.dataset.key;
  if (!current || !key || current.waiting) return;
  const codes = {interrupt:"\x03",escape:"\x1b",tab:"\t",up:"\x1b[A",down:"\x1b[B",enter:"\r"};
  if (key === "clear") current.term.clear();
  else if (codes[key]) input(current, codes[key]);
  current.term.focus();
});
open.addEventListener("click", connect);
stop.addEventListener("click", () => closeSession(true));
device.addEventListener("change", label);
window.addEventListener("pagehide", () => closeSession(false));
document.addEventListener("visibilitychange", () => {
  if (current && !document.hidden) tick(current);
});
label();
