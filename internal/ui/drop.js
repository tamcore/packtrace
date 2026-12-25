"use strict";
addEventListener("DOMContentLoaded", () => {
  const sent = new Set();
  const tell = (form, text, busy) => {
    const status = form.querySelector("[data-status]");
    if (!status) return;
    status.textContent = text;
    const bar = form.querySelector("progress");
    bar.hidden = !busy;
    (busy ? bar : status).scrollIntoView({ block: "nearest" });
  };
  const size = (form) => [...form.querySelectorAll("input[type=file]")]
    .reduce((sum, input) => sum + (input.files[0]?.size ?? 0), 0);
  // Without the Navigation API, no event tells the page that the user stopped the upload.
  const advice = globalThis.navigation ? "" : " If you stop the upload, reload this page before you try again.";

  for (const form of document.querySelectorAll("form[data-once]")) {
    form.addEventListener("submit", (event) => {
      if (sent.has(form)) {
        event.preventDefault();
        return;
      }
      if (size(form) > Number(form.dataset.limit)) {
        event.preventDefault();
        tell(form, "The upload is larger than 16 MiB. Nothing was uploaded. Select a smaller file.", false);
        return;
      }
      sent.add(form);
      tell(form, "Uploading and analyzing. Keep this page open. The next page shows the saved report, or what " +
        "Packtrace needs from you." + advice, true);
    });
  }
  globalThis.navigation?.addEventListener("navigateerror", () => {
    for (const form of sent) {
      tell(form, form.dataset.stopped ?? "The upload stopped. Packtrace possibly saved the report before that. You " +
        "can send the same .brc or .zip file again, because Packtrace does not save a recording twice. Before you " +
        "send a .csv or .txt file again, reload this page and check the saved reports.", false);
    }
    sent.clear();
  });
  addEventListener("pageshow", (event) => { if (event.persisted) location.reload(); });

  const form = document.getElementById("drop");
  if (!form) return;
  const input = form.querySelector("input[type=file]");
  const release = form.querySelector(".release");
  const hasFiles = (event) => event.dataTransfer?.types.includes("Files");
  const drag = (over) => {
    form.classList.toggle("over", over);
    release.hidden = !over;
  };
  form.querySelector("[data-drop]").hidden = false;

  addEventListener("dragover", (event) => {
    if (!hasFiles(event)) return;
    event.preventDefault();
    drag(!sent.has(form));
  });
  addEventListener("dragleave", (event) => { if (!event.relatedTarget) drag(false); });
  addEventListener("drop", (event) => {
    if (!hasFiles(event)) return;
    event.preventDefault();
    drag(false);
    if (sent.has(form)) return;
    if (event.dataTransfer.files.length !== 1) {
      tell(form, "Drop one recording, or one ZIP archive with several. Nothing was uploaded.", false);
      return;
    }
    input.files = event.dataTransfer.files;
    form.requestSubmit();
  });
});
