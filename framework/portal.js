// The portal works without this. It brings the open page into view in a menu
// that is wider than the screen, and sends a form once.
for (const nav of document.querySelectorAll(".po-menu,.po-tabs")) {
  const on = nav.querySelector("[aria-current]");
  if (on) nav.scrollLeft = on.offsetLeft - nav.offsetLeft - (nav.clientWidth - on.offsetWidth) / 2;
}
document.addEventListener("submit", e => {
  if (e.target.dataset.sent) return e.preventDefault();
  if (e.target.method === "post") e.target.dataset.sent = "yes";
});
addEventListener("pageshow", () => {
  for (const f of document.forms) delete f.dataset.sent;
});
document.addEventListener("click", e => {
  for (const d of document.querySelectorAll(".po-me[open]")) if (!d.contains(e.target)) d.open = false;
});
document.addEventListener("keydown", e => {
  if (e.key === "Escape") for (const d of document.querySelectorAll(".po-me[open]")) d.open = false;
});
