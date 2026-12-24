import { pay, getBalance, getHistory, getMerchant, reportProblem } from "./api.js";

const account = document.getElementById("account");
const content = document.getElementById("ussd-content");
const actions = document.getElementById("menu-actions");
const title = document.getElementById("step-title");
const help = document.getElementById("step-help");
const stepTag = document.getElementById("step-tag");
let step = 0;
const paymentKeys = new Map();
const deviceID = sessionStorage.getItem("pay265-ussd-device") || crypto.randomUUID();
sessionStorage.setItem("pay265-ussd-device",deviceID);

const menu = [
  ["1", "Pay merchant", () => form("Pay merchant", "Enter the merchant ID and amount.", [{ name: "merchant_code", label: "Merchant ID", placeholder: "DEMO-M265-001", required: true }, { name: "amount", label: "Amount (tambala)", placeholder: "2500", type: "number", required: true }], reviewMerchantPayment)],
  ["2", "Send money", () => form("Send money", "Enter the recipient account, amount and PIN.", [{ name: "recipient_account_id", label: "Recipient account ID", placeholder: "10000000-0000-4000-8000-000000000002", required: true }, { name: "amount", label: "Amount (tambala)", placeholder: "1000", type: "number", required: true }, { name: "pin", label: "PIN", placeholder: "4–8 digits", type: "password", required: true }], submitP2P)],
  ["3", "Balance", showBalance],
  ["4", "Last transactions", showHistory],
  ["5", "Report a problem", () => form("Report a problem", "Tell us what happened. Keep it brief.", [{ name: "category", label: "Category", placeholder: "payment, account, or other", required: true }, { name: "description", label: "Problem", placeholder: "Describe the problem", required: true }], submitProblem)],
  ["6", "Speak to an agent", () => showText("Speak to an agent", "A Pay265 support agent can help.\n\nDemo support hours: Mon–Fri, 08:00–17:00 CAT.\n\nNo call is placed by this simulator.")],
];

function renderHome() {
  step = 1; title.textContent = "Welcome"; help.textContent = "Choose a service to continue."; stepTag.textContent = "STEP 01"; content.innerHTML = "<div class='ussd-heading'>Pay265 services</div><div class='ussd-line'>Select an option:</div>";
  actions.replaceChildren();
  for (const [number, label, action] of menu) {
    const button = document.createElement("button"); button.className = "menu-action"; button.type = "button";
    const badge = document.createElement("span"); badge.className = "menu-number"; badge.textContent = number;
    const text = document.createElement("span"); text.textContent = label; button.append(badge, text); button.addEventListener("click", action); actions.append(button);
    const line = document.createElement("div"); line.className = "ussd-line"; line.textContent = `${number}. ${label}`; content.append(line);
  }
  content.insertAdjacentHTML("beforeend", "<div class='ussd-prompt'>Reply with option number.</div>");
}

function form(name, instruction, fields, submit) {
  step++; title.textContent = name; stepTag.textContent = `STEP ${String(step).padStart(2,"0")}`; help.textContent = instruction; content.replaceChildren();
  const heading=document.createElement("div");heading.className="ussd-heading";heading.textContent=name;content.append(heading);
  for(const field of fields){const line=document.createElement("div");line.className="ussd-line";line.textContent=field.label;content.append(line);const input=document.createElement("input");input.className="ussd-input";input.name=field.name;input.placeholder=field.placeholder;input.required=field.required;input.type=field.type||"text";if(input.type==="number"){input.min="1";input.step="1"}content.append(input)}
  const button=document.createElement("button");button.type="button";button.className="ussd-submit";button.textContent="Continue";button.addEventListener("click",()=>submit(Object.fromEntries([...content.querySelectorAll("input")].map(input=>[input.name,input.value.trim()]))));content.append(button);
  actions.replaceChildren();const back=document.createElement("button");back.className="menu-action";back.type="button";back.textContent="← Back to menu";back.addEventListener("click",renderHome);actions.append(back);
}

function showText(name, message, kind="", retry=null) { step++;title.textContent=name;stepTag.textContent=`STEP ${String(step).padStart(2,"0")}`;help.textContent="Your session response";content.replaceChildren();const heading=document.createElement("div");heading.className="ussd-heading";heading.textContent=name;content.append(heading);const text=document.createElement("div");text.className=`ussd-line ${kind}`;text.textContent=message;content.append(text);actions.replaceChildren();if(retry){const again=document.createElement("button");again.className="menu-action";again.type="button";again.textContent="Retry same request";again.addEventListener("click",retry);actions.append(again)}const back=document.createElement("button");back.className="menu-action";back.type="button";back.textContent="← Back to menu";back.addEventListener("click",renderHome);actions.append(back);}

function currentAccount() { return account.value; }
function amount(value) { const parsed=Number(value); if(!Number.isSafeInteger(parsed)||parsed<=0)throw new Error("Enter a positive whole amount in tambala.");return parsed; }
function idempotencyKey(body){const fingerprint=JSON.stringify(body);if(!paymentKeys.has(fingerprint))paymentKeys.set(fingerprint,crypto.randomUUID());return [fingerprint,paymentKeys.get(fingerprint)]}
async function submitMerchant(values) {
  try { const tambala=amount(values.amount);const body={type:"merchant",from_account_id:currentAccount(),merchant_code:values.merchant_code,amount_tambala:tambala};const [fingerprint,key]=idempotencyKey(body);const result=await pay(body,key,values.pin,deviceID);paymentKeys.delete(fingerprint);showText("Payment result",`${result.status||"paid"}\nAmount: ${result.amount_tambala} tambala\nReference: ${result.transfer_id||result.payment_id||"pending"}`,"success-text"); }
  catch(error){showText("Payment not completed",error.message,"error-text",()=>reviewMerchantPayment(values));}
}
async function reviewMerchantPayment(values){try{if(!values.merchant_code.trim())throw new Error("Enter a merchant ID.");const tambala=amount(values.amount);const merchant=await getMerchant(values.merchant_code.trim());form("Confirm payment",`Merchant: ${merchant.name}\nAmount: ${tambala} tambala\nEnter your PIN to confirm.`,[{name:"pin",label:"PIN",placeholder:"Enter PIN",type:"password",required:true}],(confirmation)=>submitMerchant({...values,merchant_code:merchant.merchant_code,amount:String(tambala),pin:confirmation.pin}));}catch(error){showText("Merchant not found",error.message,"error-text",()=>form("Pay merchant","Enter the merchant ID and amount.",[{name:"merchant_code",label:"Merchant ID",placeholder:"DEMO-M265-001",required:true},{name:"amount",label:"Amount (tambala)",placeholder:"2500",type:"number",required:true}],reviewMerchantPayment));}}
async function submitP2P(values) {
  try { if(!values.recipient_account_id)throw new Error("Enter a recipient account ID.");const tambala=amount(values.amount);const body={type:"p2p",from_account_id:currentAccount(),recipient_account_id:values.recipient_account_id,amount_tambala:tambala};const [fingerprint,key]=idempotencyKey(body);const result=await pay(body,key,values.pin,deviceID);paymentKeys.delete(fingerprint);showText("Transfer result",`${result.status||"paid"}\nAmount: ${result.amount_tambala} tambala\nReference: ${result.transfer_id||result.payment_id||"pending"}`,"success-text"); }
  catch(error){showText("Transfer not completed",error.message,"error-text",()=>submitP2P(values));}
}
async function showBalance(){step++;title.textContent="Balance";stepTag.textContent=`STEP ${String(step).padStart(2,"0")}`;help.textContent="Available balance from the ledger.";content.textContent="Loading balance…";actions.replaceChildren();try{const result=await getBalance(currentAccount());content.textContent=`Available balance\n${result.available_tambala} tambala`; }catch(error){content.textContent=error.message;content.classList.add("error-text")}backButton()}
async function showHistory(){step++;title.textContent="Last transactions";stepTag.textContent=`STEP ${String(step).padStart(2,"0")}`;help.textContent="Most recent ledger transfers.";content.textContent="Loading transactions…";actions.replaceChildren();try{const items=await getHistory(currentAccount());content.replaceChildren();if(!items.length){content.textContent="No transactions yet."}for(const item of items){const line=document.createElement("div");line.className="ussd-line";line.textContent=`Sender: ${item.sender_name}\nAmount: ${item.amount_tambala} tambala\nTransaction ID: ${item.id}\nDate: ${new Date(item.created_at).toLocaleString("en-MW")}`;content.append(line)}}catch(error){content.textContent=error.message;content.classList.add("error-text")}backButton()}
function backButton(){const button=document.createElement("button");button.className="menu-action";button.type="button";button.textContent="← Back to menu";button.addEventListener("click",renderHome);actions.append(button)}
async function submitProblem(values){try{if(!values.description)throw new Error("Describe the problem.");const result=await reportProblem({account_id:currentAccount(),category:values.category,description:values.description});showText("Report received",`${result.message}\nReference: ${result.id}`,"success-text")}catch(error){showText("Report not sent",error.message,"error-text")}}

account.addEventListener("change",()=>{document.getElementById("account-label").textContent=account.selectedOptions[0].textContent;renderHome()});
document.getElementById("restart").addEventListener("click",renderHome);
document.getElementById("clock").textContent=new Intl.DateTimeFormat("en-MW",{hour:"2-digit",minute:"2-digit"}).format(new Date());
renderHome();
