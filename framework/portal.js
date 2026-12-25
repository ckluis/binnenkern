// The portal works without this. It brings the open page into view in a menu
// that is wider than the screen, and sends a form once.
for (const nav of document.querySelectorAll(".po-menu,.po-tabs")) {
  const on = nav.querySelector("[aria-current]");
  if (on) nav.scrollLeft = on.offsetLeft - nav.offsetLeft - (nav.clientWidth - on.offsetWidth) / 2;
}
// A busy public form asks for a number that takes a little work to find. It
// is looked for while somebody writes, so sending rarely has to wait.
for (const form of document.querySelectorAll("form[data-work]")) {
  const work = form.elements.work, button = form.querySelector("button:not([type=button])"), words = button.textContent;
  let wanted = "go" in form.dataset;
  const wait = () => { button.disabled = true; button.textContent = say("One moment…"); };
  const worker = new Worker(form.dataset.worker);
  worker.onmessage = e => {
    work.value = e.data;
    button.disabled = false;
    button.textContent = words;
    if (wanted) form.requestSubmit(button);
  };
  worker.postMessage([form.elements.form.value, +form.dataset.work]);
  if (wanted) wait();
  form.addEventListener("submit", e => {
    if (work.value) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    wanted = true;
    wait();
  });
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
// The list of products sends only what somebody chose, and Enter in the search
// finds products.
for (const form of document.querySelectorAll("form[data-shop]")) {
  form.querySelector("[data-find]").addEventListener("keydown", e => {
    if (e.key !== "Enter") return;
    e.preventDefault();
    form.requestSubmit(form.querySelector("[value=find]"));
  });
  form.addEventListener("submit", () => {
    for (const x of form.querySelectorAll("input[type=number]")) x.disabled = !(+x.value);
  });
  addEventListener("pageshow", () => { for (const x of form.elements) x.disabled = false; });
}
// Whoever writes a question sees what may answer it already.
for (const box of document.querySelectorAll("[data-likely]")) {
  const inputs = box.closest("form").querySelectorAll("input:not([type]),textarea");
  let timer, last = "";
  const look = async () => {
    const words = [...inputs].map(x => x.value.trim()).join(" ").trim().slice(0, 500);
    if (words === last) return;
    last = words;
    const r = words.length > 5 ? await fetch(box.dataset.likely + "?like=" + encodeURIComponent(words)).catch(() => null) : null;
    if (words === last) box.innerHTML = r?.ok ? await r.text() : "";
  };
  for (const x of inputs) x.addEventListener("input", () => { clearTimeout(timer); timer = setTimeout(look, 500); });
}
// A visitor sees the times of a booking page on their own clock.
{
  const zones = document.querySelector("select[data-zone]"), own = Intl.DateTimeFormat().resolvedOptions().timeZone;
  if (zones && own) {
    if (![...zones.options].some(x => x.value === own)) zones.add(new Option(own.replaceAll("_", " "), own), 0);
    zones.value = zones.dataset.zone;
    const at = new URL(location.href);
    if (!at.searchParams.has("zone") && own !== zones.dataset.zone && !document.querySelector("[role=alert]")) {
      at.searchParams.set("zone", own);
      location.replace(at);
    }
    zones.addEventListener("change", () => zones.form.requestSubmit());
  }
}
