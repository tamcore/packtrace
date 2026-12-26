"use strict";
addEventListener("DOMContentLoaded", () => {
  const forms = document.querySelectorAll("form[data-passkey]");
  if (!globalThis.PublicKeyCredential || !navigator.credentials) return;
  const bytes = (text) => Uint8Array.from(atob(text.replaceAll("-", "+").replaceAll("_", "/")), (c) => c.charCodeAt(0));
  const text = (buffer) => btoa(String.fromCharCode(...new Uint8Array(buffer)))
    .replaceAll("+", "-").replaceAll("/", "_").replaceAll("=", "");
  const listed = (list) => list?.map((c) => ({ ...c, id: bytes(c.id) }));

  const create = async (o) => {
    const made = await navigator.credentials.create({ publicKey: { ...o, challenge: bytes(o.challenge),
      user: { ...o.user, id: bytes(o.user.id) }, excludeCredentials: listed(o.excludeCredentials) } });
    return [made, { attestationObject: text(made.response.attestationObject),
      transports: made.response.getTransports?.() ?? [] }];
  };
  const get = async (o) => {
    const found = await navigator.credentials.get({ publicKey: { ...o, challenge: bytes(o.challenge),
      allowCredentials: listed(o.allowCredentials) } });
    const { authenticatorData, signature, userHandle } = found.response;
    return [found, { authenticatorData: text(authenticatorData), signature: text(signature),
      userHandle: userHandle ? text(userHandle) : undefined }];
  };
  const reason = (error) => {
    if (error.name === "InvalidStateError") return "This device already has a passkey for your account.";
    if (error.name === "NotAllowedError") return "No passkey was used. You cancelled, or it took too long.";
    return "The passkey did not work here. Your password still works.";
  };

  for (const form of forms) {
    const status = form.querySelector("[data-status]");
    const button = form.querySelector("button");
    form.hidden = false;
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      const remember = document.getElementById("remember");
      if (remember && form.elements.remember) form.elements.remember.value = remember.checked ? "yes" : "";
      button.disabled = true;
      status.textContent = "Follow the steps of your browser or device.";
      try {
        const answer = await fetch(form.dataset.passkey, { method: "POST", body: new URLSearchParams(new FormData(form)) });
        if (!answer.ok) {
          status.textContent = await answer.text();
          button.disabled = false;
          return;
        }
        const { publicKey } = await answer.json();
        const [key, response] = await (publicKey.user ? create : get)(publicKey);
        form.elements.response.value = JSON.stringify({ id: key.id, rawId: text(key.rawId), type: key.type,
          authenticatorAttachment: key.authenticatorAttachment ?? undefined, clientExtensionResults: {},
          response: { ...response, clientDataJSON: text(key.response.clientDataJSON) } });
        if (form.elements.current) form.elements.current.value = "";
        form.submit(); // the button stays off, because another start would end this one
        return;
      } catch (error) {
        status.textContent = reason(error);
      }
      button.disabled = false;
    });
  }
  for (const note of document.querySelectorAll("[data-no-passkey]")) note.hidden = true;
});
