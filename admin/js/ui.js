export function showMessage(text, kind = "success") {
  const node = document.getElementById("message");
  if (!node) return;
  node.textContent = text;
  node.className = `message show ${kind}`;
}

function keepActiveNavVisible() {
  if (!window.matchMedia("(max-width: 820px)").matches) return;
  const nav = document.querySelector(".sidebar nav");
  const active = nav ? nav.querySelector(".nav-link.active") : null;
  if (!nav || !active) return;

  const navRect = nav.getBoundingClientRect();
  const activeRect = active.getBoundingClientRect();
  const targetLeft = activeRect.left - navRect.left + nav.scrollLeft
    - (navRect.width - activeRect.width) / 2;
  const target = Math.max(0, targetLeft);
  if (typeof nav.scrollTo === "function") {
    nav.scrollTo({ left: target, behavior: "smooth" });
  } else {
    nav.scrollLeft = target;
  }
}

window.requestAnimationFrame(keepActiveNavVisible);
window.addEventListener("resize", keepActiveNavVisible);
