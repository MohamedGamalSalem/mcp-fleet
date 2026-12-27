// Called after passkey enrollment and sign-in on the isolated HTTPS relay.
// No personal agents, external services or credentials are used.
const assert = require("node:assert/strict");
const {spawn, spawnSync, execFileSync} = require("node:child_process");
const {once} = require("node:events");
const fs = require("node:fs");
const path = require("node:path");
const https = require("node:https");
const {setTimeout:wait} = require("node:timers/promises");

const agents = [];
async function stop(child) {
  if (child.exitCode !== null || child.signalCode) return;
  const exit = once(child, "exit");
  child.kill();
  await exit;
}
module.exports = async ({relay, agent, dir, db, cert, origin, first, second, fits, relayLogs}) => {
  const {page, context, cdp, authenticatorId} = first;
  const logs = [];
  const violations = [];
  page.on("console", message => {
    if (/content security policy/i.test(message.text())) violations.push("blocked resource");
  });
  const url = origin + "/admin?view=terminal";
  const root = path.join(dir, "workspace");
  fs.mkdirSync(root);
  fs.writeFileSync(path.join(root, "README.md"), "Paper Atlas\nA field guide to the night sky.\n");
  fs.writeFileSync(path.join(root, "index.html"), "<title>Paper Atlas</title>\n");
  fs.writeFileSync(path.join(root, "styles.css"), "body { color: navy; }\n");
  function enroll(name, readOnly, folder = root) {
    const created = execFileSync(relay, ["enroll","create","--name",name,"--db",db], {encoding:"utf8"});
    const config = path.join(dir, name + ".json");
    const args = ["enroll","--config",config,"--relay",origin,"--tls-ca",cert,"--name",name,
      "--root",folder,"--code",created.match(/^enrollment code: (\S+)/m)[1]];
    if (readOnly) args.push("--read-only");
    assert.equal(spawnSync(agent,args,{stdio:"ignore"}).status, 0, "test device enrollment");
    return config;
  }
  function run(config, enabled) {
    const args = ["run","--config",config];
    if (enabled) args.push("--dashboard-terminal");
    const child = spawn(agent, args, {stdio:["ignore","ignore","pipe"]});
    child.stderr.on("data", chunk => logs.push(chunk));
    agents.push(child);
    return child;
  }
  const readOnly = enroll("reading-room", true);
  const config = enroll("studio-linux", false);
  const alternate = path.join(dir, "empty-workspace");
  fs.mkdirSync(alternate);
  run(enroll("atlas", false, alternate), true);
  assert.equal(spawnSync(agent,["run","--config",readOnly,"--dashboard-terminal"],{stdio:"ignore",timeout:3000}).status, 1);
  run(readOnly, false);
  let live = run(config, true);
  // Create independent app grants before the owner opens Terminal. Keep all
  // credentials inside this test process and use the disposable CA for TLS.
  const machine = "studio-linux";
  function app(name, grants) {
    const raw = execFileSync(relay, ["token","create","--name",name,"--machines",machine,
      "--grant",machine + "=" + grants,"--ttl","5m","--db",db], {encoding:"utf8"});
    const auth = "Bearer " + raw.match(/^client token: (\S+)/m)[1];
    return (route, body) => new Promise((resolve,reject) => {
      const headers = {"Content-Type":"application/json", Accept:"application/json, text/event-stream", Authorization:auth};
      if (route === "/admin") Object.assign(headers, {Origin:origin, "X-Fleet-Terminal":"begin"});
      const req = https.request(origin + route, {
        method:"POST", family:4, ca:fs.readFileSync(cert), headers, agent:false
      }, res => {
        let text = "";
        res.setEncoding("utf8");
        res.on("data", part => text += part);
        res.on("end", () => resolve({status:res.statusCode, text}));
        res.on("error", reject);
      });
      req.setTimeout(5000, () => req.destroy(Error("test request timed out")));
      req.on("error", reject);
      req.end(JSON.stringify(body));
    });
  }
  const reader = app("reader","read");
  const editor = app("editor","read,write,git");
  const shell = app("shell","shell");
  async function call(client, name, args, denied=false) {
    const response = await client("/mcp", {jsonrpc:"2.0",id:1,method:"tools/call",
      params:{name,arguments:{machine,...args}}});
    assert.equal(response.status, 200, name + " HTTP result");
    const data = response.text.split("\n").find(line => line.startsWith("data:"));
    const message = JSON.parse(data ? data.slice(5) : response.text);
    assert.equal(!!(message.error || message.result?.isError), denied, name + " client scope");
    return message.result?.content?.[0]?.text;
  }
  const openButton = page.getByRole("button", {name:"Open terminal", exact:true});
  const stopButton = page.getByRole("button", {name:"End session"});
  const screen = page.locator(".xterm-rows");
  const connected = async () => {
    await page.locator('[data-state="live"]').waitFor();
    await screen.waitFor();
  };
  const chooser = page.locator("#terminal-device");
  async function selectDemo() {
    assert.equal(await chooser.inputValue(), "");
    assert(await openButton.isDisabled());
    const target = await chooser.locator("option[data-name=studio-linux]").getAttribute("value");
    await chooser.selectOption(target);
  }
  async function ready() {
    for (let i=0;i<24;i++) {
      await page.goto(url);
      if (await openButton.isVisible() && await chooser.locator("[data-name]").count() === 2 &&
          await chooser.locator("option:disabled").filter({hasText:"Read-only"}).count()) {
        await selectDemo();
        return;
      }
      await wait(120);
    }
    throw Error("eligible test agent did not connect");
  }
  async function type(text) {
    await page.keyboard.type(text);
    await page.keyboard.press("Enter");
  }
  await ready();
  assert(await page.locator("option:disabled").filter({hasText:"Read-only"}).count());
  await fits(page,"terminal-ready");
  // Cancel a prompt before the authenticator has confirmed anything.
  await cdp.send("WebAuthn.setAutomaticPresenceSimulation", {authenticatorId, enabled:false});
  try {
    await openButton.click();
    await page.locator('[data-state="waiting"]').waitFor();
    await page.getByRole("button", {name:"Cancel", exact:true}).click();
    await page.getByText("Verification canceled", {exact:true}).waitFor();
    assert.equal(await page.locator(".xterm").count(), 0);
  } finally {
    await cdp.send("WebAuthn.setAutomaticPresenceSimulation", {authenticatorId, enabled:true});
  }
  const currentCounter = async () => (await cdp.send("WebAuthn.getCredentials",{authenticatorId})).credentials[0].signCount;
  // The second virtual authenticator advanced its counter independently.
  // Verify clone detection first, then model syncing the latest assertion.
  await openButton.click();
  await page.getByText("Terminal didn’t open", {exact:true}).waitFor();
  assert.equal(await page.locator(".xterm").count(),0);
  const sync = await second.cdp.send("WebAuthn.getCredentials", {authenticatorId:second.authenticatorId});
  await cdp.send("WebAuthn.clearCredentials",{authenticatorId});
  await cdp.send("WebAuthn.addCredential",{authenticatorId,credential:sync.credentials[0]});
  console.log("PASS canceled terminal confirmation and stale authenticator counter denied");
  const count = await currentCounter();
  await openButton.click();
  await connected();
  assert((await currentCounter()) > count, "missing fresh passkey assertion");
  await type("cat README.md");
  await page.getByText("A field guide", {exact:false}).first().waitFor();
  await fits(page,"terminal-live");
  // Even an app with its own shell permission cannot see the owner's shell.
  assert.deepEqual(JSON.parse(await call(shell, "list_sessions", {})), []);
  assert.equal((await shell("/admin", {machine,cols:80,rows:24})).status, 401);
  assert((await call(reader, "read_file", {path:"README.md"})).includes("Paper Atlas"));
  await call(reader, "write_file", {path:"forbidden.txt",content:"denied"}, true);
  await call(reader, "list_sessions", {}, true);
  assert(!fs.existsSync(path.join(root,"forbidden.txt")));
  execFileSync("git",["init","-q"],{cwd:root});
  await call(editor, "write_file", {path:"change.txt",content:"approved"});
  assert.equal(fs.readFileSync(path.join(root,"change.txt"),"utf8"),"approved");
  assert((await call(editor, "git_status", {path:"."})).includes("change.txt"));
  await call(editor, "list_sessions", {}, true);
  console.log("PASS live MCP read, write and Git grants, denied access and owner terminal isolation");
  assert.equal(await page.locator("#terminal-device").isDisabled(), true);
  assert.equal(await page.evaluate(() => location.search.includes("ticket") || !!localStorage.length || !!sessionStorage.length), false);
  let confirmedPaste = false;
  page.once("dialog", async dialog => {
    confirmedPaste = dialog.type() === "confirm";
    await dialog.dismiss();
  });
  await page.locator(".xterm-helper-textarea").evaluate(node => {
    const data = new DataTransfer();
    data.setData("text/plain", "echo paste-marker\n");
    node.dispatchEvent(new ClipboardEvent("paste",{bubbles:true,cancelable:true,clipboardData:data}));
  });
  assert(confirmedPaste);
  await page.keyboard.press("Control+Shift+ArrowDown");
  assert(await page.getByRole("button",{name:"Ctrl+C"}).evaluate(node => document.activeElement === node));
  await page.locator(".xterm").click();
  await page.keyboard.press("Shift+Tab");
  assert(await stopButton.evaluate(node => document.activeElement === node));
  await page.locator(".xterm").click();
  await type("sleep 30");
  await page.waitForFunction(() => document.querySelector(".xterm-rows").textContent.includes("sleep 30"));
  assert(!(await page.locator(".xterm-rows").textContent()).includes("paste-marker"));
  await page.getByRole("button",{name:"Ctrl+C"}).click();
  await type("printf 'interrupted\\n' > activity.txt");
  for (let i=0; i<30 && !fs.existsSync(path.join(root,"activity.txt")); i++) await wait(100);
  assert.equal(fs.readFileSync(path.join(root,"activity.txt"),"utf8").trim(),"interrupted");
  await context.setOffline(true);
  await page.locator('[data-state="waiting"]').waitFor();
  await context.setOffline(false);
  await connected();
  await type("echo once >> check.txt");
  await page.waitForFunction(() => document.querySelector(".xterm-rows").textContent.includes("check.txt"));
  await type("exit 7");
  await page.getByText("Shell exited", {exact:true}).waitFor();
  assert.equal(fs.readFileSync(path.join(root,"check.txt"),"utf8").trim(),"once");
  assert((await page.locator("#terminal-status").innerText()).includes("7"));
  assert.equal(await page.locator(".xterm").count(),0);
  console.log("PASS owner step-up, read-only denial, terminal I/O, focus escape, reconnect, exit and no browser storage");
  await page.setViewportSize({width:320,height:760});
  await openButton.click();
  await connected();
  await fits(page,"terminal-mobile");
  await page.setViewportSize({width:1180,height:820});
  await stopButton.click();
  await page.getByText("Session ended", {exact:true}).waitFor();
  await openButton.click();
  await connected();
  await stop(live);
  await page.getByText("Session ended", {exact:true}).waitFor();
  live = run(config,true);
  await ready();
  assert.equal(await page.locator(".xterm").count(),0);
  await openButton.click();
  await connected();
  await page.reload();
  await openButton.waitFor();
  await selectDemo();
  assert.equal(await page.locator(".xterm").count(),0);
  await openButton.click();
  await connected();
  console.log("PASS resize, End session, agent reconnect and reload require new verification");
  const loggedOut = page.waitForResponse(r => r.url() === origin + "/admin/logout");
  await page.getByRole("button", {name:"Log out", exact:true}).click();
  assert.equal((await loggedOut).status(), 303);
  await page.getByRole("button", {name:"Sign in with a passkey"}).click();
  await page.getByRole("heading",{name:"Fleet overview"}).waitFor();
  await page.locator(".machine-summary").filter({hasText:"studio-linux"}).click();
  await page.getByRole("link",{name:"Open terminal on studio-linux"}).click();
  assert.equal(await chooser.locator("option:checked").getAttribute("data-name"),"studio-linux");
  await openButton.click();
  await connected();
  assert(!fs.existsSync(path.join(alternate, "check.txt")));
  console.log("PASS exact machine selection, terminal logout, device shortcut and fresh sign-in");
  const audit = execFileSync(relay, ["audit","list","--db",db],{encoding:"utf8"});
  for (const event of ["open","exit","stop","rejected"]) assert(audit.includes("tool=terminal_" + event));
  const diagnostics = audit + Buffer.concat(logs).toString() + Buffer.concat(relayLogs).toString();
  for (const secret of ["Paper Atlas","check.txt","activity.txt","cat README.md","tab_","adm_","csrf_","fmc_","flt_"]) {
    assert(!diagnostics.includes(secret), "sensitive content in logs or audit");
  }
  assert.deepEqual(violations, []);
  console.log("PASS declined multiline paste, shell interrupt, lifecycle audit, no input, output or tokens in logs, no CSP exceptions");
  // The parent removes the passkey from the other browser while this shell is live.
  await second.page.getByRole("heading",{name:"Passkeys",exact:true}).waitFor();
};
module.exports.stop = () => Promise.all(agents.map(stop));
