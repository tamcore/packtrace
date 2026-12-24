"use strict";
addEventListener("DOMContentLoaded", () => {
  for (const status of document.querySelectorAll("[data-password]")) {
    const form = status.closest("form");
    const { new: password, repeat } = form.elements;
    const check = () => {
      const isShort = [...password.value].length < password.minLength;
      const isOther = repeat.value !== password.value;
      let text = "The new passwords match.";
      if (isShort) text = "The new password is too short. Use at least 12 characters.";
      else if (!repeat.value) text = "The new password is long enough. Repeat it.";
      else if (isOther) text = "The new passwords do not match yet.";
      password.setCustomValidity(isShort ? text : "");
      repeat.setCustomValidity(!isShort && isOther ? "The new passwords do not match." : "");
      if (status.textContent !== text) status.textContent = text;
    };
    password.addEventListener("input", check);
    repeat.addEventListener("input", check);
  }
});
