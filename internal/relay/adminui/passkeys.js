(() => {
  "use strict";

  const login = document.querySelector("#passkey-login");
  const form = document.querySelector("#passkey-add");
  const terminal = document.querySelector("#open-terminal");
  if (!login && !form && !terminal) return;
  const status = document.querySelector(terminal ? "#terminal-status" : ".passkey-status");
  const fallback = document.querySelector("#code-option");
  if (!window.isSecureContext || !window.PublicKeyCredential || !navigator.credentials) {
    status.textContent = "Passkeys aren’t available in this browser. Use a recent browser over HTTPS or sign in with a code.";
    return;
  }

  // Older WebAuthn browsers lack the JSON helpers. Only convert the binary
  // fields specified by WebAuthn. The authenticator handles all signing.
  const decode = value => Uint8Array.from(atob(value.replace(/-/g, "+").replace(/_/g, "/")), c => c.charCodeAt(0));
  function encode(value) {
    let binary = "";
    for (const b of new Uint8Array(value)) binary += String.fromCharCode(b);
    return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  }

  function options(data) {
    if (!form && PublicKeyCredential.parseRequestOptionsFromJSON) {
      return PublicKeyCredential.parseRequestOptionsFromJSON(data);
    }
    if (form && PublicKeyCredential.parseCreationOptionsFromJSON) {
      return PublicKeyCredential.parseCreationOptionsFromJSON(data);
    }
    data.challenge = decode(data.challenge);
    if (data.user) data.user.id = decode(data.user.id);
    for (const item of data.excludeCredentials || []) item.id = decode(item.id);
    return data;
  }

  function serialize(key) {
    if (key.toJSON) return key.toJSON();
    const r = key.response;
    const response = {clientDataJSON: encode(r.clientDataJSON)};
    if (form) {
      response.attestationObject = encode(r.attestationObject);
      if (r.getTransports) response.transports = r.getTransports();
    } else {
      response.authenticatorData = encode(r.authenticatorData);
      response.signature = encode(r.signature);
      if (r.userHandle) response.userHandle = encode(r.userHandle);
    }
    return {id: key.id, type: key.type, rawId: encode(key.rawId), response,
      clientExtensionResults: key.getClientExtensionResults()};
  }

  if (terminal) {
    window.fleetAssertion = async (data, signal) => {
      const key = await navigator.credentials.get({publicKey: options(data), signal});
      if (!key) throw new Error("cancelled");
      return serialize(key);
    };
    return;
  }

  async function post(step, data) {
    const headers = {"Content-Type": "application/json"};
    if (form) headers["X-Fleet-CSRF"] = form.elements.csrf.value;
    const action = form ? "register" : "login";
    const res = await fetch("/admin/passkeys/" + action + "/" + step, {
      method: "POST", headers, body: JSON.stringify(data),
      credentials: "same-origin", mode: "same-origin", redirect: "error"
    });
    if (!res.ok) throw new Error(String(res.status));
    if (step === "begin") return (await res.json()).publicKey;
  }

  const button = login || form.querySelector("button");
  const control = login || form;
  control.hidden = false;
  if (fallback && !fallback.querySelector(".error")) fallback.open = false;
  control.addEventListener(login ? "click" : "submit", async event => {
    event.preventDefault();
    if (button.disabled) return;
    if (form && !form.elements.name.value.trim()) {
      status.textContent = "Give the passkey a name you’ll recognize.";
      form.elements.name.focus();
      return;
    }
    button.disabled = true;
    status.textContent = "Follow the prompt on your device.";
    try {
      const data = await post("begin", form ? {name: form.elements.name.value.trim()} : {});
      const publicKey = options(data);
      const key = form ? await navigator.credentials.create({publicKey}) : await navigator.credentials.get({publicKey});
      if (!key) throw new Error("cancelled");
      await post("finish", serialize(key));
      const pairing = ["/admin/pair", "/admin/pair/", "/admin/pair/login"].includes(location.pathname);
      location.replace(form ? "/admin/passkeys" : pairing ? "/admin/pair" : "/admin");
    } catch (err) {
      if (err.name === "InvalidStateError") {
        status.textContent = "This passkey is already saved. Choose a different authenticator.";
      } else if (err.message === "403" && form) {
        status.textContent = "Sign out and sign back in, then add the passkey within 10 minutes.";
      } else if (err.message === "429") {
        status.textContent = "Too many attempts. Wait a minute and try again.";
      } else {
        status.textContent = form
          ? "Passkey wasn’t saved. Retry with your phone or a different device."
          : "Couldn’t sign in. Try again, choose your phone, or use a one-time code.";
      }
      button.disabled = false;
    }
  });
})();
