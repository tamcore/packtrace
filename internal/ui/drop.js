"use strict";
addEventListener("DOMContentLoaded", () => {
  const sent = new WeakSet();
  for (const form of document.querySelectorAll("form[data-once]")) {
    form.addEventListener("submit", (event) => {
      if (sent.has(form)) event.preventDefault();
      else sent.add(form);
    });
  }
  addEventListener("pageshow", (event) => { if (event.persisted) location.reload(); });

  const form = document.getElementById("drop");
  if (!form) return;
  const input = form.querySelector("input[type=file]");
  const status = form.querySelector("[data-status]");
  const bar = form.querySelector("progress");
  const hasFiles = (event) => event.dataTransfer?.types.includes("Files");

  addEventListener("dragover", (event) => {
    if (!hasFiles(event)) return;
    event.preventDefault();
    form.classList.add("over");
  });
  addEventListener("dragleave", (event) => { if (!event.relatedTarget) form.classList.remove("over"); });
  addEventListener("drop", (event) => {
    if (!hasFiles(event)) return;
    event.preventDefault();
    form.classList.remove("over");
    if (sent.has(form)) return;
    if (event.dataTransfer.files.length !== 1) {
      status.textContent = "Drop one recording, or one ZIP archive with several. Nothing was uploaded.";
      return;
    }
    input.files = event.dataTransfer.files;
    form.requestSubmit();
  });
  // Runs before the guard above, so that the user can replace a file that is too large.
  addEventListener("submit", (event) => {
    if (event.target !== form) return;
    if (input.files[0]?.size > Number(form.dataset.limit)) {
      event.preventDefault();
      event.stopPropagation();
      status.textContent = "This file is larger than 16 MiB. Nothing was uploaded.";
      return;
    }
    status.textContent = "Uploading and analyzing. Keep this page open.";
    bar.hidden = false;
  }, true);
});
