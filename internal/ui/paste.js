"use strict";
addEventListener("DOMContentLoaded", () => {
  if (!isSecureContext || !navigator.clipboard?.readText) return;
  for (const button of document.querySelectorAll("[data-paste]")) {
    const field = document.getElementById(button.getAttribute("aria-controls"));
    const status = document.getElementById(field.id + "-paste");
    const valid = new RegExp(`^(?:${field.pattern})$`);
    field.addEventListener("input", () => { status.textContent = ""; });
    button.addEventListener("click", async () => {
      status.textContent = "";
      const vin = (await navigator.clipboard.readText().catch(() => null))?.trim();
      let text = "The clipboard has no valid VIN. Your entry did not change. A VIN has 17 letters and digits, " +
        "without I, O and Q.";
      if (vin === undefined) {
        text = "The browser did not give access to the clipboard. Your entry did not change. Type the VIN, or paste " +
          "it into the field.";
      } else if (valid.test(vin)) {
        field.value = vin;
        field.dispatchEvent(new Event("input", { bubbles: true }));
        text = "VIN pasted. Check it before you continue.";
      }
      status.textContent = text;
      field.focus();
    });
    button.hidden = false;
  }
});
