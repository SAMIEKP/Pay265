import { setMerchantStatus } from "./api.js";
import { loadDashboard, showMessage } from "./dashboard.js";

document.addEventListener("click", async (event) => {
  const button = event.target.closest(".merchant-action");
  if (!button) return;
  button.disabled = true;
  try { await setMerchantStatus(button.dataset.code, button.dataset.status); await loadDashboard(); showMessage(`Merchant ${button.dataset.status === "suspended" ? "suspended" : "reactivated"}.`); }
  catch (error) { showMessage(error.message, "error"); }
  finally { button.disabled = false; }
});
