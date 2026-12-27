// A temporary HTTPS relay and a virtual WebAuthn authenticator. No hardware,
// saved credentials, network service or personal browser profile is used.
const assert = require("node:assert/strict");
const { spawn, execFileSync } = require("node:child_process");
const { once } = require("node:events");
const fs = require("node:fs");
const net = require("node:net");
const os = require("node:os");
const path = require("node:path");
const { setTimeout: wait } = require("node:timers/promises");
const tls = require("node:tls");
const { chromium } = require("playwright-core");
const testTerminal = process.argv[3] ? require("./test-terminal.cjs") : null;

async function test(relay, dir) {
  const listener = net.createServer();
  listener.listen(0, "127.0.0.1");
  await once(listener, "listening");
  const port = listener.address().port;
  await new Promise(resolve => listener.close(resolve));
  const origin = "https://localhost:" + port;
  const db = path.join(dir, "relay.db");
  const key = path.join(dir, "local.key");
  const cert = path.join(dir, "local.pem");
  execFileSync("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1", "-subj", "/CN=localhost",
    "-addext", "subjectAltName=DNS:localhost", "-keyout", key, "-out", cert], {stdio: "ignore"});

  // Optional local upgrade check with an independently verified v0.6.1 binary.
  // Both versions use only the disposable database, profile and certificate.
  const previous = process.env.FLEET_TEST_PREVIOUS_RELAY;
  let server;
  const relayLogs = [];
  async function start(exe = relay) {
    server = spawn(exe, ["serve", "--listen", "127.0.0.1:" + port, "--public-url", origin,
      "--tls-cert", cert, "--tls-key", key, "--allow", "127.0.0.1", "--db", db], {stdio: ["ignore", "ignore", "pipe"]});
    server.stderr.on("data", chunk => relayLogs.push(chunk));
    const ca = fs.readFileSync(cert);
    for (let i = 0; i < 100 && server.exitCode === null; i++) {
      const socket = tls.connect({host: "127.0.0.1", servername: "localhost", port, ca});
      try {
        await once(socket, "secureConnect");
        return;
      } catch (error) {
        if (error.code !== "ECONNREFUSED") throw error;
        await wait(50);
      } finally {
        socket.destroy();
      }
    }
    throw Error("relay did not become ready");
  }
  async function stop() {
    if (server?.exitCode === null && !server.signalCode) {
      const exit = once(server, "exit");
      server.kill();
      await exit;
    }
  }
  function code() {
    const result = execFileSync(relay, ["oauth", "code", "--db", db], {encoding: "utf8"});
    return result.match(/^approval code: (\S+)/m)[1];
  }
  // Trust only the generated test issuer in Chromium's disposable profile.
  // Linux Chromium versions use either of these two NSS database paths.
  const home = path.join(dir, "browser-home");
  for (const local of [".pki/nssdb", ".local/share/pki/nssdb"]) {
    const nss = path.join(home, local);
    fs.mkdirSync(nss, {recursive:true});
    execFileSync("certutil", ["-N", "-d", "sql:" + nss, "--empty-password"]);
    execFileSync("certutil", ["-A", "-d", "sql:" + nss, "-n", "Fleet test CA", "-t", "C,,", "-i", cert]);
  }
  const browser = await chromium.launch({executablePath: process.env.CHROME_BIN, headless: true, chromiumSandbox:true,
    env: {...process.env, HOME:home, XDG_DATA_HOME:path.join(home, ".local/share"), XDG_CONFIG_HOME:path.join(home, ".config")}});
  const browserErrors = [];
  async function client(width, legacy = false) {
    const context = await browser.newContext({viewport: {width, height: 820}});
    await context.route("**/*", route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort());
    const page = await context.newPage();
    if (legacy) {
      await page.addInitScript(() => {
        for (const method of ["parseCreationOptionsFromJSON", "parseRequestOptionsFromJSON"]) {
          Object.defineProperty(PublicKeyCredential, method, {value: undefined});
        }
        Object.defineProperty(PublicKeyCredential.prototype, "toJSON", {value: undefined});
      });
    }
    page.setDefaultTimeout(8000);
    page.on("pageerror", error => browserErrors.push(error.name));
    const cdp = await context.newCDPSession(page);
    await cdp.send("WebAuthn.enable");
    const { authenticatorId } = await cdp.send("WebAuthn.addVirtualAuthenticator", {options: {
      protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true,
      isUserVerified: true, automaticPresenceSimulation: true
    }});
    return {context, page, cdp, authenticatorId};
  }
  async function fits(page, label) {
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), label + " overflows");
    if (process.env.FLEET_TEST_SHOTS) await page.screenshot({path: path.join(process.env.FLEET_TEST_SHOTS, label + ".png"), fullPage: true});
  }
  async function unlock(page) {
    await page.getByLabel("Approval code").fill(code());
    await page.getByRole("button", {name: "Sign in", exact:true}).click();
    await page.getByRole("heading", {name:"Fleet overview"}).waitFor();
  }
  async function signIn(page) {
    await page.getByRole("button", {name:"Sign in with a passkey"}).click();
    await page.getByRole("heading", {name:"Fleet overview"}).waitFor();
  }
  try {
    await start(previous || relay);
    const first = await client(1180);
    const {page} = first;
    await page.goto(origin);
    assert.equal(page.url(), origin + "/admin");
    await fits(page, "first-login");
    await unlock(page);
    await page.getByText("Set up a passkey").click();
    await page.getByLabel("Passkey name").fill("Personal phone");
    await page.getByRole("button", {name:"Save passkey"}).click();
    await page.getByText("Personal phone", {exact:true}).waitFor();
    await page.getByText("Passkey sign-in is ready").waitFor();
    assert.equal(await page.locator("#dashboard-address").textContent(), origin + "/admin");
    await first.context.grantPermissions(["clipboard-read", "clipboard-write"], {origin});
    await page.getByRole("button", {name:"Copy dashboard link"}).click();
    await page.getByRole("button", {name:"Copied"}).waitFor();
    assert.equal(await page.evaluate(() => navigator.clipboard.readText()), origin + "/admin");
    await fits(page, "passkeys");
    const { credentials } = await first.cdp.send("WebAuthn.getCredentials", {authenticatorId: first.authenticatorId});
    assert.equal(credentials.length, 1);
    assert(credentials[0].isResidentCredential);
    assert.equal(credentials[0].rpId, "localhost");
    console.log("PASS first owner code, discoverable passkey, dashboard layout");
    if (previous) {
      await stop();
      await start();
      await page.reload();
    }
    await page.getByRole("link", {name:"Terminal", exact:true}).click();
    await page.getByText("A code alone", {exact:false}).waitFor();
    assert.equal(await page.locator("#open-terminal").count(), 0);
    console.log("PASS one-time code alone cannot start a dashboard shell");

    await page.getByRole("button", {name:"Log out", exact:true}).click();
    await fits(page, "login");
    if (process.env.FLEET_TEST_SHOTS) {
      await page.locator(".login-panel").screenshot({path: path.join(process.env.FLEET_TEST_SHOTS, "passkey-login.png")});
    }
    await page.evaluate(() => {
      navigator.credentials.get = async () => { throw new DOMException("Canceled", "NotAllowedError"); };
    });
    const signInButton = page.getByRole("button", {name:"Sign in with a passkey"});
    await signInButton.click();
    await page.getByText("Couldn’t sign in.", {exact: false}).waitFor();
    assert(await signInButton.isEnabled());
    await page.getByText("Use a one-time code", {exact:true}).click();
    await page.getByLabel("Approval code").waitFor();
    const noScript = await browser.newContext({javaScriptEnabled: false});
    const fallback = await noScript.newPage();
    await fallback.goto(origin);
    assert(await fallback.getByLabel("Approval code").isVisible());
    assert(!(await fallback.locator("#passkey-login").isVisible()));
    await noScript.close();
    console.log("PASS canceled sign-in and code fallback without JavaScript");
    await stop();
    await start();
    await page.reload();
    await signIn(page);
    await fits(page, "devices");
    if (previous) {
      await stop();
      await start(previous);
      await page.goto(origin + "/admin");
      await page.getByRole("button", {name:"Log out", exact:true}).click();
      await signIn(page);
      await stop();
      await start();
      await page.goto(origin + "/admin?view=terminal");
      await page.getByText("A code alone", {exact:false}).waitFor();
      assert.equal(await page.locator("#open-terminal").count(), 0);
      console.log("PASS upgrade and rollback with original passkey, old owner session needs fresh verification");
    }
    await page.getByRole("button", {name:"Log out", exact:true}).click();
    await page.goto(origin + "/admin/pair");
    await page.getByRole("button", {name:"Sign in with a passkey"}).click();
    await page.getByRole("heading", {name:"Pair a device", exact:true}).waitFor();
    await page.goto(origin + "/admin");
    console.log("PASS passkey sign-in from a direct pairing link");
    const second = await client(320, true);
    const synced = await first.cdp.send("WebAuthn.getCredentials", {authenticatorId: first.authenticatorId});
    await second.cdp.send("WebAuthn.addCredential", {authenticatorId: second.authenticatorId, credential: synced.credentials[0]});
    await second.page.goto(origin);
    await fits(second.page, "other-browser-login");
    await signIn(second.page);
    await fits(second.page, "other-browser-devices");
    await second.page.getByRole("link", {name:"Passkeys", exact:true}).click();
    await fits(second.page, "other-browser-passkeys");
    console.log("PASS relay restart, new browser with synced test passkey, legacy WebAuthn JSON, mobile layout");

    if (process.argv[3]) {
      await testTerminal({relay, agent:path.resolve(process.argv[3]), dir, db, cert, origin, first, second, fits, relayLogs});
    }

    await second.page.getByText("Remove", {exact:true}).click();
    await second.page.getByRole("button", {name:"Remove and sign out everywhere"}).click();
    await second.page.getByLabel("Approval code").waitFor();
    if (process.argv[3]) {
      await page.getByText("Session ended", {exact: true}).waitFor();
      assert.equal(await page.locator(".xterm").count(), 0);
    }
    await page.reload();
    await page.getByLabel("Approval code").waitFor();
    assert.equal(await page.locator("#passkey-login").count(), 0);
    await unlock(page);
    await page.getByText("Set up a passkey").waitFor();
    assert.deepEqual(browserErrors, []);
    console.log("PASS lost-key removal, all browsers signed out, owner code recovery");
  } finally {
    try {
      if (testTerminal) await testTerminal.stop();
    } finally {
      await stop();
      await browser.close();
    }
  }
}

if (!process.argv[2]) throw Error("usage: node scripts/test-passkeys.cjs PATH_TO_FLEET_RELAY [PATH_TO_FLEET_AGENT]");
const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fleet-passkey-"));
test(path.resolve(process.argv[2]), dir)
  .catch(err => {console.error(err); process.exitCode = 1;})
  .finally(() => fs.rmSync(dir, {recursive:true, force:true}));
