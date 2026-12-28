import { setMerchantStatus } from "./api.js";
import { getMerchants } from "./api.js";
import { showMessage } from "./ui.js";

const byId = (id) => document.getElementById(id);
const shortID = (value) => `${value.slice(0, 8)}…${value.slice(-4)}`;

function cell(row, text, className = "") {
  const td = document.createElement("td");
  td.textContent = text;
  if (className) td.className = className;
  row.append(td);
  return td;
}

async function loadMerchants() {
  const merchants = await getMerchants();
  const body = byId("merchants-body");
  body.replaceChildren();
  if (!merchants.length) {
    const row = document.createElement("tr");
    const td = cell(row, "No merchants registered yet.", "empty-state");
    td.colSpan = 5;
    body.append(row);
    return;
  }
  for (const merchant of merchants) {
    const row = document.createElement("tr");
    cell(row, merchant.display_name);
    cell(row, merchant.merchant_code, "id-cell");
    cell(row, shortID(merchant.account_id), "id-cell");
    const status = cell(row, "");
    const pill = document.createElement("span");
    pill.className = `status-pill ${merchant.status}`;
    pill.textContent = merchant.status;
    status.append(pill);
    const actionCell = cell(row, "", "align-right");
    const button = document.createElement("button");
    button.type = "button";
    button.className = "row-action merchant-action";
    button.textContent = merchant.status === "suspended" ? "Reactivate" : "Suspend";
    button.dataset.code = merchant.merchant_code;
    button.dataset.status = merchant.status === "suspended" ? "active" : "suspended";
    actionCell.append(button);
    body.append(row);
  }
}

if (byId("today")) byId("today").textContent = new Intl.DateTimeFormat("en-MW", { dateStyle: "full" }).format(new Date());
if (byId("auth-form")) byId("auth-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  try { await loadMerchants(); showMessage("Connected to Pay265 admin."); }
  catch (error) { showMessage(error.message, "error"); }
});
if (byId("refresh-button")) byId("refresh-button").addEventListener("click", async () => {
  try { await loadMerchants(); showMessage("Merchants refreshed."); }
  catch (error) { showMessage(error.message, "error"); }
});

document.addEventListener("click", async (event) => {
  const button = event.target.closest(".merchant-action");
  if (!button) return;
  button.disabled = true;
  try { await setMerchantStatus(button.dataset.code, button.dataset.status); await loadMerchants(); showMessage(`Merchant ${button.dataset.status === "suspended" ? "suspended" : "reactivated"}.`); }
  catch (error) { showMessage(error.message, "error"); }
  finally { button.disabled = false; }
});
