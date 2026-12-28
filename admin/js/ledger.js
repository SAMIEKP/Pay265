import { checkLedger } from "./api.js";
import { showMessage } from "./ui.js";

const byId = (id) => document.getElementById(id);
if (byId("today")) byId("today").textContent = new Intl.DateTimeFormat("en-MW", { dateStyle: "full" }).format(new Date());
if (byId("auth-form")) byId("auth-form").addEventListener("submit", (event) => {
  event.preventDefault();
  showMessage("Access details ready. Run the ledger check.");
});

if (byId("ledger-check")) byId("ledger-check").addEventListener("click", async (event) => {
  const button = event.currentTarget; button.disabled = true; button.textContent = "Checking…";
  const result = document.getElementById("ledger-result");
  try {
    const check = await checkLedger(); const balanced = check.balanced;
    result.classList.toggle("fail", !balanced);
    const debits = Number(check.debits_tambala || 0).toLocaleString("en-MW");
    const credits = Number(check.credits_tambala || 0).toLocaleString("en-MW");
    result.lastElementChild.textContent = balanced
      ? `Balanced · Debits ${debits} · Credits ${credits} tambala`
      : `Imbalanced · Debits ${debits} · Credits ${credits} · ${check.unbalanced_transfers} unbalanced transfer(s)`;
    showMessage(balanced ? "Ledger check passed." : "Ledger check found an imbalance.", balanced ? "success" : "error");
  } catch (error) { result.classList.add("fail"); result.lastElementChild.textContent = "Check failed"; showMessage(error.message, "error"); }
  finally { button.disabled = false; button.innerHTML = 'Run ledger check <span>→</span>'; }
});
