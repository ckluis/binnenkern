// The address follows the name of the company until somebody writes their own.
const form = document.querySelector("form[data-once]"), { company, word } = form.elements;
let own = word.value !== "";
word.addEventListener("input", () => { own = word.value !== ""; });
company.addEventListener("input", () => {
  if (own) return;
  word.value = company.value.normalize("NFD").replace(/\p{Mn}/gu, "").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^[-0-9]+/, "").slice(0, 24).replace(/-+$/, "");
});
form.addEventListener("submit", e => {
  if (form.dataset.sent) return e.preventDefault();
  form.dataset.sent = "yes";
});
addEventListener("pageshow", () => { delete form.dataset.sent; });
