import { getSummary, getTransactions, getMerchants, setMerchantStatus } from "./api.js";
import { showMessage } from "./ui.js";

const byId = (id) => document.getElementById(id);
const money = (tambala) => new Intl.NumberFormat("en-MW", { style: "currency", currency: "MWK", maximumFractionDigits: 2 }).format(Number(tambala || 0) / 100);
const dateTime = (value) => new Intl.DateTimeFormat("en-MW", { dateStyle: "medium", timeStyle: "short" }).format(new Date(value));
const shortID = (value) => `${value.slice(0, 8)}…${value.slice(-4)}`;

function cell(row, text, className = "") {
  const td = document.createElement("td");
  td.textContent = text;
  if (className) td.className = className;
  row.append(td);
  return td;
}

function renderTransactions(transactions) {
  const body = byId("transactions-body");
  if (!body) return;
  body.replaceChildren();
  if (!transactions.length) {
    const row = document.createElement("tr");
    const td = cell(row, "No transfers recorded yet.", "empty-state");
    td.colSpan = 6;
    body.append(row);
    return;
  }
  for (const item of transactions) {
    const row = document.createElement("tr");
    cell(row, item.id, "id-cell");
    cell(row, item.sender_name);
    cell(row, shortID(item.from_account_id), "id-cell");
    cell(row, shortID(item.to_account_id), "id-cell");
    cell(row, money(item.amount_tambala), "amount-cell");
    cell(row, dateTime(item.created_at));
    body.append(row);
  }
}

function renderMerchants(merchants) {
  const body = byId("merchants-body");
  if (!body) return;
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

function renderSummary(summary) {
  byId("volume").textContent = money(summary.volume_tambala);
  byId("transaction-count").textContent = Number(summary.transaction_count).toLocaleString("en-MW");
  byId("merchant-count").textContent = Number(summary.active_merchants).toLocaleString("en-MW");
  byId("merchant-subtitle").textContent = `${summary.suspended_merchants} suspended`;
  byId("dispute-count").textContent = Number(summary.open_disputes).toLocaleString("en-MW");
  const alerts = byId("alerts"); alerts.replaceChildren();
  byId("alert-count").textContent = summary.alerts.length;
  if (!summary.alerts.length) { const empty = document.createElement("p"); empty.className = "empty-state"; empty.textContent = "No active alerts. Platform checks look clear."; alerts.append(empty); return; }
  for (const item of summary.alerts) { const row = document.createElement("div"); row.className = "alert-item"; row.textContent = item; alerts.append(row); }
}

export async function loadDashboard() {
  const [summary, transactions, merchants] = await Promise.all([
    getSummary(),
    getTransactions(),
    getMerchants()
  ]);
  renderSummary(summary);
  renderTransactions(transactions);
  renderMerchants(merchants);
}

if (byId("today")) byId("today").textContent = new Intl.DateTimeFormat("en-MW", { dateStyle: "full" }).format(new Date());
if (byId("auth-form")) byId("auth-form").addEventListener("submit", async (event) => { event.preventDefault(); try { await loadDashboard(); showMessage("Connected to Pay265 admin."); } catch (error) { showMessage(error.message, "error"); } });
if (byId("refresh-button")) byId("refresh-button").addEventListener("click", async () => { try { await loadDashboard(); showMessage("Dashboard refreshed."); } catch (error) { showMessage(error.message, "error"); } });

document.addEventListener("click", async (event) => {
  const button = event.target.closest(".merchant-action");
  if (!button) return;
  button.disabled = true;
  try {
    await setMerchantStatus(button.dataset.code, button.dataset.status);
    await loadDashboard();
    showMessage(`Merchant ${button.dataset.status === "suspended" ? "suspended" : "reactivated"}.`);
  } catch (error) {
    showMessage(error.message, "error");
  } finally {
    button.disabled = false;
  }
});
