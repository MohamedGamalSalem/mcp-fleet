// Called after passkey enrollment and sign-in on the isolated HTTPS relay.
// No personal agents, external services or credentials are used.
const assert = require("node:assert/strict");
const {spawn, spawnSync, execFileSync} = require("node:child_process");
const {once} = require("node:events");
const fs = require("node:fs");
const path = require("node:path");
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
  const currentCounter = async () => (await cdp.send("WebAuthn.getCredentials",{authenticatorId})).credentials[0].signCount;
  // The second virtual authenticator advanced its counter independently.
  // Verify clone detection first, then model syncing the latest assertion.
  await openButton.click();
  await page.getByText("Terminal didn’t open", {exact:true}).waitFor();
  assert.equal(await page.locator(".xterm").count(),0);
  const sync = await second.cdp.send("WebAuthn.getCredentials", {authenticatorId:second.authenticatorId});
  await cdp.send("WebAuthn.clearCredentials",{authenticatorId});
  await cdp.send("WebAuthn.addCredential",{authenticatorId,credential:sync.credentials[0]});
  console.log("PASS stale authenticator counter denied");
  const count = await currentCounter();
  await openButton.click();
  await connected();
  assert((await currentCounter()) > count, "missing fresh passkey assertion");
  await type("cat README.md");
  await page.getByText("A field guide", {exact:false}).first().waitFor();
  await fits(page,"terminal-live");
  assert.equal(await page.locator("#terminal-device").isDisabled(), true);
  assert.equal(await page.evaluate(() => location.search.includes("ticket") || !!localStorage.length || !!sessionStorage.length), false);
  await page.keyboard.press("Control+Shift+ArrowDown");
  assert(await page.getByRole("button",{name:"Ctrl+C"}).evaluate(node => document.activeElement === node));
  await page.locator(".xterm").click();
  await page.keyboard.press("Shift+Tab");
  assert(await stopButton.evaluate(node => document.activeElement === node));
  await page.locator(".xterm").click();
  await type("sleep 30");
  await page.waitForFunction(() => document.querySelector(".xterm-rows").textContent.includes("sleep 30"));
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
  for (const secret of ["Paper Atlas","check.txt","activity.txt","cat README.md","tab_","adm_","csrf_","fmc_"]) {
    assert(!diagnostics.includes(secret), "sensitive content in logs or audit");
  }
  assert.deepEqual(violations, []);
  console.log("PASS shell interrupt, lifecycle audit, no input, output or tokens in logs, no CSP exceptions");
  // The parent removes the passkey from the other browser while this shell is live.
  await second.page.getByRole("heading",{name:"Passkeys",exact:true}).waitFor();
};
module.exports.stop = () => Promise.all(agents.map(stop));
