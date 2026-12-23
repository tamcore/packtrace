"use strict";
const root = document.documentElement;
const store = {
  get() { try { return localStorage.getItem("theme"); } catch { return null; } },
  set(v) { try { v ? localStorage.setItem("theme", v) : localStorage.removeItem("theme"); } catch { /* storage blocked: choice lasts for this page only */ } },
};
const apply = (v) => { if (v === "light" || v === "dark") root.dataset.theme = v; else delete root.dataset.theme; };
apply(store.get());
addEventListener("DOMContentLoaded", () => {
  const select = document.getElementById("theme");
  if (!select) return;
  select.value = root.dataset.theme || "";
  select.hidden = false;
  select.addEventListener("change", () => { apply(select.value); store.set(root.dataset.theme); });
});
