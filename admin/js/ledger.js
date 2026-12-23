import { checkLedger } from "./api.js";
import { showMessage } from "./dashboard.js";

document.getElementById("ledger-check").addEventListener("click", async (event) => {
  const button = event.currentTarget; button.disabled = true; button.textContent = "Checking…";
  const result = document.getElementById("ledger-result");
  try {
    const check = await checkLedger(); const balanced = check.balanced;
    result.classList.toggle("fail", !balanced);
    result.lastElementChild.textContent = balanced ? `Balanced · ${check.debits_tambala.toLocaleString("en-MW")} tambala` : `${check.unbalanced_transfers} unbalanced transfer(s)`;
    showMessage(balanced ? "Ledger check passed." : "Ledger check found an imbalance.", balanced ? "success" : "error");
  } catch (error) { result.classList.add("fail"); result.lastElementChild.textContent = "Check failed"; showMessage(error.message, "error"); }
  finally { button.disabled = false; button.innerHTML = 'Run ledger check <span>→</span>'; }
});
