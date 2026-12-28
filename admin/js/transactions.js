import { getTransactions } from "./api.js";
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

async function loadTransactions() {
  const transactions = await getTransactions();
  const body = byId("transactions-body");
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

if (byId("today")) byId("today").textContent = new Intl.DateTimeFormat("en-MW", { dateStyle: "full" }).format(new Date());
if (byId("auth-form")) byId("auth-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  try { await loadTransactions(); showMessage("Connected to Pay265 admin."); }
  catch (error) { showMessage(error.message, "error"); }
});
if (byId("refresh-button")) byId("refresh-button").addEventListener("click", async () => {
  try { await loadTransactions(); showMessage("Transactions refreshed."); }
  catch (error) { showMessage(error.message, "error"); }
});
